package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"aihub/internal/catalog"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

type UpstreamModel struct {
	UpstreamModel string   `json:"upstream_model"`
	PublicID      string   `json:"public_id"`
	Vendor        string   `json:"vendor"`
	ModelName     string   `json:"model_name"`
	Exists        bool     `json:"exists"`
	InputCost     *float64 `json:"input_cost,omitempty"`
	CachedInput   *float64 `json:"cached_input_cost,omitempty"`
	OutputCost    *float64 `json:"output_cost,omitempty"`
	Currency      string   `json:"currency,omitempty"`
	PriceSource   string   `json:"price_source,omitempty"`
	CostUnit      string   `json:"cost_unit,omitempty"`
}

type ModelSnapshot struct {
	ProviderID int64           `json:"provider_id"`
	Slug       string          `json:"slug"`
	FetchedAt  string          `json:"fetched_at"`
	OK         bool            `json:"ok"`
	Error      string          `json:"error"`
	Items      []UpstreamModel `json:"items"`
}

type ImportItem struct {
	UpstreamModel string   `json:"upstream_model"`
	Vendor        string   `json:"vendor"`
	DisplayName   string   `json:"display_name"`
	InputCost     *float64 `json:"input_cost"`
	CachedInput   *float64 `json:"cached_input_cost"`
	OutputCost    *float64 `json:"output_cost"`
	Currency      string   `json:"currency"`
	CostSource    string   `json:"cost_source"`
	CostUnit      string   `json:"cost_unit"`
}

type ImportResult struct {
	UpstreamModel string `json:"upstream_model"`
	PublicID      string `json:"public_id"`
	Status        string `json:"status"`
	Message       string `json:"message,omitempty"`
	ID            int64  `json:"id,omitempty"`
}

func (s *PG) ProviderUpstream(ctx context.Context, id int64) (slug, family, prefix, base, key, status string, err error) {
	var enc []byte
	err = s.pool.QueryRow(ctx, `
		SELECT slug, protocol_family, path_prefix, base_url, upstream_key_enc, status FROM providers WHERE id=$1
	`, id).Scan(&slug, &family, &prefix, &base, &enc, &status)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", "", "", "", "", "", ErrNotFound
	}
	if err != nil {
		return "", "", "", "", "", "", err
	}
	if prefix == "" {
		prefix = DefaultPathPrefix
	}
	if s.box != nil && len(enc) > 0 {
		key, err = s.box.Open(enc)
	}
	return slug, family, prefix, base, key, status, err
}

func (s *PG) SaveModelSnapshot(ctx context.Context, providerID int64, ok bool, reason string, items []UpstreamModel) error {
	if items == nil {
		items = []UpstreamModel{}
	}
	raw, err := json.Marshal(items)
	if err != nil {
		return err
	}
	_, err = s.pool.Exec(ctx, `
		INSERT INTO provider_model_snapshots (provider_id, ok, error, items)
		VALUES ($1,$2,$3,$4)
	`, providerID, ok, reason, raw)
	return err
}

func (s *PG) MarkExisting(ctx context.Context, providerID int64, items []UpstreamModel) error {
	for i := range items {
		var n int
		err := s.pool.QueryRow(ctx, `
			SELECT COUNT(*) FROM models
			WHERE public_id=$1 OR (provider_id=$2 AND upstream_model=$3)
		`, items[i].PublicID, providerID, items[i].UpstreamModel).Scan(&n)
		if err != nil {
			return err
		}
		items[i].Exists = n > 0
	}
	return nil
}

func (s *PG) ImportModels(ctx context.Context, providerID int64, protocols []string, items []ImportItem) ([]ImportResult, error) {
	slug, _, _, base, _, status, err := s.ProviderUpstream(ctx, providerID)
	if err != nil {
		return nil, err
	}
	if status != "active" {
		return nil, fmt.Errorf("供应商未启用")
	}
	if len(protocols) == 0 {
		protocols = []string{"chat"}
	}
	out := make([]ImportResult, 0, len(items))
	for _, item := range items {
		upstream := strings.TrimSpace(item.UpstreamModel)
		res := ImportResult{UpstreamModel: upstream}
		if upstream == "" {
			res.Status = "error"
			res.Message = "上游模型名为空"
			out = append(out, res)
			continue
		}
		publicID := PublicID(slug, upstream)
		res.PublicID = publicID
		vendor, modelName := SplitUpstream(upstream)
		if item.Vendor != "" {
			vendor = item.Vendor
		}
		display := item.DisplayName
		if display == "" {
			display = publicID
		}
		var existing int64
		err := s.pool.QueryRow(ctx, `
			SELECT id FROM models WHERE public_id=$1 OR (provider_id=$2 AND upstream_model=$3)
		`, publicID, providerID, upstream).Scan(&existing)
		if err == nil {
			res.Status = "exists"
			res.Message = "已存在"
			res.ID = existing
			// 之前导入时目录里还没有报价的模型，重新导入时补上成本参考。
			if (item.InputCost != nil || item.OutputCost != nil) && !s.hasUpstreamCost(ctx, existing) {
				unit := item.CostUnit
				if unit == "" {
					unit = catalog.UnitTokens
				}
				_ = s.SaveUpstreamCost(ctx, existing, item.InputCost, item.CachedInput, item.OutputCost, item.Currency, unit, "catalog")
			}
			out = append(out, res)
			continue
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			res.Status = "error"
			res.Message = err.Error()
			out = append(out, res)
			continue
		}
		id, err := s.insertImported(ctx, providerID, publicID, upstream, vendor, modelName, display, protocols)
		if err != nil {
			var pgErr *pgconn.PgError
			if errors.As(err, &pgErr) && pgErr.Code == "23505" {
				res.Status = "exists"
				res.Message = "已存在"
				out = append(out, res)
				continue
			}
			res.Status = "error"
			res.Message = err.Error()
			out = append(out, res)
			continue
		}
		cost := item
		if cost.InputCost == nil && cost.OutputCost == nil {
			// 上游模型列表没有报价时，用内置价格目录作为参考成本。
			if ref := catalog.MatchFor(upstream, base); ref != nil {
				cost.InputCost, cost.CachedInput, cost.OutputCost = &ref.Input, ref.CachedInput, &ref.Output
				cost.Currency = ref.Currency
				cost.CostSource = "catalog"
				cost.CostUnit = ref.Unit
			}
		}
		if cost.InputCost != nil || cost.OutputCost != nil || cost.CachedInput != nil {
			if cost.CostSource == "" {
				cost.CostSource = "upstream"
			}
			if cost.CostUnit == "" {
				cost.CostUnit = catalog.UnitTokens
			}
			_ = s.SaveUpstreamCost(ctx, id, cost.InputCost, cost.CachedInput, cost.OutputCost, cost.Currency, cost.CostUnit, cost.CostSource)
		}
		res.Status = "created"
		res.ID = id
		out = append(out, res)
	}
	return out, nil
}

func (s *PG) insertImported(ctx context.Context, providerID int64, publicID, upstream, vendor, modelName, display string, protocols []string) (int64, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback(ctx)
	var id int64
	err = tx.QueryRow(ctx, `
		INSERT INTO models (alias, public_id, provider_id, upstream_model, vendor, model_name, display_name, client_protocols, status)
		VALUES ($1,$1,$2,$3,$4,$5,$6,$7,'disabled')
		RETURNING id
	`, publicID, providerID, upstream, vendor, modelName, display, protocols).Scan(&id)
	if err != nil {
		return 0, err
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO model_routes (model_id, provider_id, upstream_model, priority, status)
		VALUES ($1,$2,$3,10,'active')
	`, id, providerID, upstream); err != nil {
		return 0, err
	}
	if err := tx.Commit(ctx); err != nil {
		return 0, err
	}
	return id, nil
}

func (s *PG) SaveUpstreamCost(ctx context.Context, modelID int64, input, cachedInput, output *float64, currency, unit, source string) error {
	if unit == "" {
		unit = catalog.UnitTokens
	}
	_, err := s.pool.Exec(ctx, `
		INSERT INTO model_upstream_costs (model_id, input_cost, cached_input_cost, output_cost, currency, unit, source, updated_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,now())
		ON CONFLICT (model_id) DO UPDATE SET
			input_cost = EXCLUDED.input_cost,
			cached_input_cost = EXCLUDED.cached_input_cost,
			output_cost = EXCLUDED.output_cost,
			currency = EXCLUDED.currency,
			unit = EXCLUDED.unit,
			source = EXCLUDED.source,
			updated_at = now()
	`, modelID, input, cachedInput, output, currency, unit, source)
	return err
}

func bindModelIdentity(ctx context.Context, tx pgx.Tx, id int64, in ModelInput) error {
	display := in.DisplayName
	if display == "" {
		display = in.Alias
	}
	if len(in.Routes) != 1 {
		_, err := tx.Exec(ctx, `
			UPDATE models SET public_id = COALESCE(NULLIF(public_id, ''), alias),
			                  display_name = CASE WHEN display_name = '' THEN $2 ELSE display_name END,
			                  model_name = CASE WHEN model_name = '' THEN alias ELSE model_name END
			WHERE id=$1
		`, id, display)
		if err != nil {
			return err
		}
		if len(in.Routes) > 1 {
			_, err = tx.Exec(ctx, `
				INSERT INTO model_migration_diffs (model_id, alias, reason, routes)
				SELECT $1, $2, '模型挂了多条路由，未自动拆分', '[]'::jsonb
				WHERE NOT EXISTS (SELECT 1 FROM model_migration_diffs WHERE model_id=$1)
			`, id, in.Alias)
		}
		return err
	}
	route := in.Routes[0]
	var slug string
	if err := tx.QueryRow(ctx, `SELECT slug FROM providers WHERE id=$1`, route.ProviderID).Scan(&slug); err != nil {
		return err
	}
	vendor, modelName := SplitUpstream(route.UpstreamModel)
	publicID := PublicID(slug, route.UpstreamModel)
	_, err := tx.Exec(ctx, `
		UPDATE models SET public_id=$2, provider_id=$3, upstream_model=$4, vendor=$5, model_name=$6, display_name=$7
		WHERE id=$1
	`, id, publicID, route.ProviderID, route.UpstreamModel, vendor, modelName, display)
	return err
}

func (s *PG) HasSellingPrice(ctx context.Context, modelID int64) (bool, error) {
	_, ok, err := s.CurrentPrice(ctx, modelID, time.Now())
	return ok, err
}

func (s *PG) hasUpstreamCost(ctx context.Context, modelID int64) bool {
	var one int
	return s.pool.QueryRow(ctx, "SELECT 1 FROM model_upstream_costs WHERE model_id=$1", modelID).Scan(&one) == nil
}

// BackfillCatalogCosts 给还没有成本参考的模型补上价格目录里的报价。
// 价格目录更新后，已导入的模型不会自动重新读取，这里在启动时补一次。
func (s *PG) BackfillCatalogCosts(ctx context.Context) (int, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT DISTINCT ON (m.id) m.id, m.upstream_model, p.base_url
		FROM models m
		JOIN model_routes r ON r.model_id = m.id AND r.status = 'active'
		JOIN providers p ON p.id = r.provider_id
		LEFT JOIN model_upstream_costs c ON c.model_id = m.id
		WHERE c.model_id IS NULL AND m.upstream_model <> ''
		ORDER BY m.id, r.priority
	`)
	if err != nil {
		return 0, err
	}
	defer rows.Close()
	type pending struct {
		id       int64
		upstream string
		base     string
	}
	var items []pending
	for rows.Next() {
		var it pending
		if err := rows.Scan(&it.id, &it.upstream, &it.base); err != nil {
			return 0, err
		}
		items = append(items, it)
	}
	if err := rows.Err(); err != nil {
		return 0, err
	}
	n := 0
	for _, it := range items {
		ref := catalog.MatchFor(it.upstream, it.base)
		if ref == nil {
			continue
		}
		if err := s.SaveUpstreamCost(ctx, it.id, &ref.Input, ref.CachedInput, &ref.Output, ref.Currency, ref.Unit, "catalog"); err != nil {
			return n, err
		}
		n++
	}
	return n, nil
}

// BackfillPlaceholderSellPrices 把输入、输出都写成 1 的占位售价换成价格目录里的人民币单价。
// 1 美元在迁移后会变成 7.2 元，这两种都按占位价处理。目录对不上的模型保持原售价。
func (s *PG) BackfillPlaceholderSellPrices(ctx context.Context) (int, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT DISTINCT ON (m.id) m.id, m.upstream_model, p.base_url, price.id, price.input_price, price.output_price
		FROM models m
		JOIN model_routes r ON r.model_id = m.id AND r.status = 'active'
		JOIN providers p ON p.id = r.provider_id
		JOIN LATERAL (
			SELECT id, input_price, output_price
			FROM model_prices
			WHERE model_id = m.id AND effective_at <= now()
			  AND (effective_until IS NULL OR effective_until > now())
			ORDER BY effective_at DESC
			LIMIT 1
		) price ON true
		WHERE m.upstream_model <> ''
		  AND price.input_price = price.output_price
		  AND price.input_price IN (1, 7.2)
		ORDER BY m.id, r.priority
	`)
	if err != nil {
		return 0, err
	}
	defer rows.Close()
	type pending struct {
		modelID, priceID int64
		upstream, base   string
		input, output    float64
	}
	var items []pending
	for rows.Next() {
		var it pending
		if err := rows.Scan(&it.modelID, &it.upstream, &it.base, &it.priceID, &it.input, &it.output); err != nil {
			return 0, err
		}
		items = append(items, it)
	}
	if err := rows.Err(); err != nil {
		return 0, err
	}
	n := 0
	now := time.Now()
	for _, it := range items {
		ref := catalog.MatchFor(it.upstream, it.base)
		if ref == nil {
			continue
		}
		unit := ref.Unit
		if unit == "" {
			unit = catalog.UnitTokens
		}
		if unit != catalog.UnitTokens {
			continue
		}
		input, currency := ScaleUSD(ref.Input, ref.Currency)
		output, _ := ScaleUSD(ref.Output, ref.Currency)
		if currency == "" {
			currency = "CNY"
		}
		if input == it.input && output == it.output {
			continue
		}
		var cached *float64
		if ref.CachedInput != nil {
			cached = ScaleUSDPtr(ref.CachedInput, ref.Currency)
		}
		tx, err := s.pool.Begin(ctx)
		if err != nil {
			return n, err
		}
		if _, err := tx.Exec(ctx, `UPDATE model_prices SET effective_until=$2 WHERE id=$1`, it.priceID, now); err != nil {
			_ = tx.Rollback(ctx)
			return n, err
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO model_prices (model_id, input_price, output_price, cached_input_price, currency, effective_at)
			VALUES ($1,$2,$3,$4,$5,$6)
		`, it.modelID, input, output, cached, currency, now); err != nil {
			_ = tx.Rollback(ctx)
			return n, err
		}
		if err := tx.Commit(ctx); err != nil {
			return n, err
		}
		n++
	}
	return n, nil
}

func near(a, b float64) bool {
	d := a - b
	if d < 0 {
		d = -d
	}
	return d < 1e-6
}

// BackfillCNYCatalogPrices 纠正被按美元汇率放大的人民币目录价。
// 国内厂商报价本身是人民币，若售价或成本正好等于目录价乘 7.2，就改回目录里的人民币单价。
func (s *PG) BackfillCNYCatalogPrices(ctx context.Context) (int, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT DISTINCT ON (m.id) m.id, m.upstream_model, p.base_url, price.id, price.input_price, price.output_price
		FROM models m
		JOIN model_routes r ON r.model_id = m.id AND r.status = 'active'
		JOIN providers p ON p.id = r.provider_id
		JOIN LATERAL (
			SELECT id, input_price, output_price
			FROM model_prices
			WHERE model_id = m.id AND effective_at <= now()
			  AND (effective_until IS NULL OR effective_until > now())
			ORDER BY effective_at DESC
			LIMIT 1
		) price ON true
		WHERE m.upstream_model <> ''
		ORDER BY m.id, r.priority
	`)
	if err != nil {
		return 0, err
	}
	defer rows.Close()
	type pending struct {
		modelID, priceID int64
		upstream, base   string
		input, output    float64
	}
	var items []pending
	for rows.Next() {
		var it pending
		if err := rows.Scan(&it.modelID, &it.upstream, &it.base, &it.priceID, &it.input, &it.output); err != nil {
			return 0, err
		}
		items = append(items, it)
	}
	if err := rows.Err(); err != nil {
		return 0, err
	}
	n := 0
	now := time.Now()
	for _, it := range items {
		ref := catalog.MatchFor(it.upstream, it.base)
		if ref == nil || ref.Currency != "CNY" {
			continue
		}
		unit := ref.Unit
		if unit == "" {
			unit = catalog.UnitTokens
		}
		if unit != catalog.UnitTokens {
			continue
		}
		if !near(it.input, ref.Input*DefaultUSDCNY) || !near(it.output, ref.Output*DefaultUSDCNY) {
			continue
		}
		var cached *float64
		if ref.CachedInput != nil {
			v := *ref.CachedInput
			cached = &v
		}
		tx, err := s.pool.Begin(ctx)
		if err != nil {
			return n, err
		}
		if _, err := tx.Exec(ctx, `UPDATE model_prices SET effective_until=$2 WHERE id=$1`, it.priceID, now); err != nil {
			_ = tx.Rollback(ctx)
			return n, err
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO model_prices (model_id, input_price, output_price, cached_input_price, currency, effective_at)
			VALUES ($1,$2,$3,$4,'CNY',$5)
		`, it.modelID, ref.Input, ref.Output, cached, now); err != nil {
			_ = tx.Rollback(ctx)
			return n, err
		}
		if err := tx.Commit(ctx); err != nil {
			return n, err
		}
		n++
	}
	costs, err := s.backfillCNYCatalogCosts(ctx)
	if err != nil {
		return n, err
	}
	return n + costs, nil
}

func (s *PG) backfillCNYCatalogCosts(ctx context.Context) (int, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT DISTINCT ON (m.id) m.id, m.upstream_model, p.base_url, c.input_cost, c.output_cost, COALESCE(c.currency, '')
		FROM models m
		JOIN model_routes r ON r.model_id = m.id AND r.status = 'active'
		JOIN providers p ON p.id = r.provider_id
		JOIN model_upstream_costs c ON c.model_id = m.id
		WHERE m.upstream_model <> ''
		ORDER BY m.id, r.priority
	`)
	if err != nil {
		return 0, err
	}
	defer rows.Close()
	type pending struct {
		id            int64
		upstream      string
		base          string
		input, output *float64
		currency      string
	}
	var items []pending
	for rows.Next() {
		var it pending
		if err := rows.Scan(&it.id, &it.upstream, &it.base, &it.input, &it.output, &it.currency); err != nil {
			return 0, err
		}
		items = append(items, it)
	}
	if err := rows.Err(); err != nil {
		return 0, err
	}
	n := 0
	for _, it := range items {
		if it.input == nil || it.output == nil || it.currency != "CNY" {
			continue
		}
		ref := catalog.MatchFor(it.upstream, it.base)
		if ref == nil || ref.Currency != "CNY" {
			continue
		}
		if !near(*it.input, ref.Input*DefaultUSDCNY) || !near(*it.output, ref.Output*DefaultUSDCNY) {
			continue
		}
		unit := ref.Unit
		if unit == "" {
			unit = catalog.UnitTokens
		}
		if err := s.SaveUpstreamCost(ctx, it.id, &ref.Input, ref.CachedInput, &ref.Output, "CNY", unit, "catalog"); err != nil {
			return n, err
		}
		n++
	}
	return n, nil
}
