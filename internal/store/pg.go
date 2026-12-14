package store

import (
	"context"
	"fmt"
	"io/fs"
	"sort"
	"strings"
	"time"

	"aihub/internal/cryptox"
	"aihub/internal/usage"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type PG struct {
	pool *pgxpool.Pool
	box  *cryptox.Box
}

func NewPG(ctx context.Context, dsn string, box *cryptox.Box) (*PG, error) {
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		return nil, err
	}
	cfg.MaxConns = 8
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, err
	}
	return &PG{pool: pool, box: box}, nil
}

func (s *PG) Close() { s.pool.Close() }

func (s *PG) Ping(ctx context.Context) error { return s.pool.Ping(ctx) }

func (s *PG) Pool() *pgxpool.Pool { return s.pool }

func (s *PG) Migrate(ctx context.Context) error {
	entries, err := fs.ReadDir(migrationFS, "migrations")
	if err != nil {
		return err
	}
	var names []string
	for _, e := range entries {
		if !e.IsDir() && strings.HasSuffix(e.Name(), ".sql") {
			names = append(names, e.Name())
		}
	}
	sort.Strings(names)
	for _, name := range names {
		version := strings.TrimSuffix(name, ".sql")
		var n int
		err := s.pool.QueryRow(ctx, `SELECT COUNT(*) FROM schema_migrations WHERE version=$1`, version).Scan(&n)
		if err == nil && n > 0 {
			continue
		}
		body, err := fs.ReadFile(migrationFS, "migrations/"+name)
		if err != nil {
			return err
		}
		tx, err := s.pool.Begin(ctx)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, string(body)); err != nil {
			_ = tx.Rollback(ctx)
			return fmt.Errorf("migration %s: %w", name, err)
		}
		if _, err := tx.Exec(ctx, `INSERT INTO schema_migrations(version) VALUES ($1) ON CONFLICT DO NOTHING`, version); err != nil {
			_ = tx.Rollback(ctx)
			return err
		}
		if err := tx.Commit(ctx); err != nil {
			return err
		}
	}
	return nil
}

func (s *PG) Authenticate(ctx context.Context, keyHash string) (*Principal, error) {
	var p Principal
	var tenant *string
	err := s.pool.QueryRow(ctx, `
		SELECT a.id, a.username, NULL, k.id, k.expires_at, k.model_scope_mode, k.allowed_models, k.capture_payload
		FROM tokens k
		JOIN admin_users a ON a.id = k.user_id
		WHERE k.key_hash = $1 AND k.status = 'active' AND a.status = 'active'
	`, keyHash).Scan(&p.UserID, &p.Name, &tenant, &p.TokenID, &p.ExpiresAt, &p.ModelScopeMode, &p.AllowedModels, &p.CapturePayload)
	if err != nil {
		if err == pgx.ErrNoRows {
			return nil, ErrNotFound
		}
		return nil, err
	}
	if tenant != nil {
		p.TenantID = *tenant
	}
	return &p, nil
}

func (s *PG) UpsertEndUser(ctx context.Context, userID int64, externalID string) (int64, error) {
	var id int64
	err := s.pool.QueryRow(ctx, `
		INSERT INTO end_users (user_id, external_user_id)
		VALUES ($1, $2)
		ON CONFLICT (user_id, external_user_id)
		DO UPDATE SET external_user_id = EXCLUDED.external_user_id
		RETURNING id
	`, userID, externalID).Scan(&id)
	return id, err
}

func (s *PG) UpsertSession(ctx context.Context, userID int64, endUserID *int64, externalSessionID string) error {
	_, err := s.pool.Exec(ctx, `
		INSERT INTO sessions (user_id, end_user_id, external_session_id)
		VALUES ($1, $2, $3)
		ON CONFLICT (user_id, external_session_id)
		DO UPDATE SET last_seen_at = now(),
		              end_user_id = COALESCE(EXCLUDED.end_user_id, sessions.end_user_id)
	`, userID, endUserID, externalSessionID)
	return err
}

func (s *PG) ResolveModel(ctx context.Context, alias string) (*ResolvedModel, error) {
	return s.resolveModel(ctx, alias)
}

func (s *PG) resolveModelLegacy(ctx context.Context, alias string) (*ResolvedModel, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT m.id, m.alias, m.client_protocols,
		       r.id, r.provider_id, p.name, p.protocol_family, p.supports_responses, p.supported_endpoints, p.base_url, p.path_prefix, p.upstream_key_enc,
		       r.upstream_model, r.priority, c.input_cost,
		       p.timeout_first_byte_ms, p.timeout_idle_ms, p.timeout_total_ms
		FROM models m
		JOIN model_routes r ON r.model_id = m.id AND r.status = 'active'
		JOIN providers p ON p.id = r.provider_id AND p.status = 'active'
		LEFT JOIN route_upstream_costs c ON c.model_route_id = r.id
		WHERE m.alias = $1 AND m.status = 'active'
		ORDER BY r.priority ASC, r.id ASC
	`, alias)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out *ResolvedModel
	for rows.Next() {
		var (
			id, routeID, providerID int64
			al, pname, family, base string
			prefix                  string
			upstream                string
			protocols               []string
			supports                bool
			endpoints               []string
			enc                     []byte
			priority                int
			cost                    *float64
			fb, idle, total         int
		)
		if err := rows.Scan(&id, &al, &protocols, &routeID, &providerID, &pname, &family, &supports, &endpoints, &base, &prefix, &enc, &upstream, &priority, &cost, &fb, &idle, &total); err != nil {
			return nil, err
		}
		if out == nil {
			out = &ResolvedModel{ID: id, Alias: al, Protocols: protocols}
		}
		key := ""
		if s.box != nil && len(enc) > 0 {
			plain, err := s.box.Open(enc)
			if err != nil {
				return nil, fmt.Errorf("decrypt provider key: %w", err)
			}
			key = plain
		}
		if len(endpoints) > 0 {
			supports = false
			for _, ep := range endpoints {
				if ep == "responses" {
					supports = true
				}
			}
		}
		out.Routes = append(out.Routes, Route{
			ProviderID:         providerID,
			ProviderName:       pname,
			ProtocolFamily:     family,
			SupportsResponses:  supports,
			SupportedEndpoints: endpoints,
			BaseURL:            base,
			PathPrefix:         prefix,
			UpstreamKey:        key,
			UpstreamModel:      upstream,
			Priority:           priority,
			ID:                 routeID,
			UpstreamCost:       cost,
			FirstByte:          time.Duration(fb) * time.Millisecond,
			Idle:               time.Duration(idle) * time.Millisecond,
			Total:              time.Duration(total) * time.Millisecond,
		})
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if out == nil {
		var exists int
		err := s.pool.QueryRow(ctx, `SELECT COUNT(*) FROM models WHERE alias=$1 AND status='active'`, alias).Scan(&exists)
		if err != nil {
			return nil, err
		}
		if exists == 0 {
			return nil, ErrNotFound
		}
		return &ResolvedModel{Alias: alias, Routes: nil}, nil
	}
	return out, nil
}

func (s *PG) ListModels(ctx context.Context) ([]PublicModel, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT public_id, alias FROM models WHERE status='active' ORDER BY public_id, alias
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	seen := map[string]bool{}
	var out []PublicModel
	add := func(id string) {
		if id == "" || seen[id] {
			return
		}
		seen[id] = true
		out = append(out, PublicModel{ID: id, OwnedBy: "aihub"})
	}
	for rows.Next() {
		var publicID, alias string
		if err := rows.Scan(&publicID, &alias); err != nil {
			return nil, err
		}
		add(publicID)
		add(alias)
	}
	return out, rows.Err()
}

func (s *PG) CurrentPrice(ctx context.Context, modelID int64, at time.Time) (Price, bool, error) {
	var p Price
	var currency string
	err := s.pool.QueryRow(ctx, `
		SELECT id, input_price, output_price, cached_input_price, cache_write_price, reasoning_price, COALESCE(currency, '')
		FROM model_prices
		WHERE model_id=$1 AND effective_at <= $2
		  AND (effective_until IS NULL OR effective_until > $2)
		ORDER BY effective_at DESC
		LIMIT 1
	`, modelID, at).Scan(&p.ID, &p.Input, &p.Output, &p.CachedInput, &p.CacheWrite, &p.Reasoning, &currency)
	if err == pgx.ErrNoRows {
		return Price{}, false, nil
	}
	if err != nil {
		return Price{}, false, err
	}
	p = priceInCNY(p, currency)
	return p, true, nil
}

func (s *PG) Limits(ctx context.Context, userID int64) (Limits, error) {
	var l Limits
	err := s.pool.QueryRow(ctx, `
		SELECT rpm_limit, tpm_limit, tpd_limit, concurrency_limit, daily_spend_limit, total_spend_limit FROM admin_users WHERE id=$1
	`, userID).Scan(&l.RPM, &l.TPM, &l.TPD, &l.Concurrency, &l.DailySpend, &l.TotalSpend)
	if err == pgx.ErrNoRows {
		return Limits{}, ErrNotFound
	}
	return l, err
}

func (s *PG) Spend(ctx context.Context, userID int64) (float64, float64, error) {
	var today, total float64
	err := s.pool.QueryRow(ctx, `
		SELECT
			COALESCE(SUM(cost) FILTER (WHERE created_at >= date_trunc('day', now())), 0),
			COALESCE(SUM(cost), 0)
		FROM usage_records
		WHERE user_id=$1
	`, userID).Scan(&today, &total)
	return today, total, err
}

func (s *PG) InsertUsage(ctx context.Context, rows []usage.Record) error {
	if len(rows) == 0 {
		return nil
	}
	_, err := s.pool.CopyFrom(ctx,
		pgx.Identifier{"usage_records"},
		[]string{
			"request_id", "protocol", "user_id", "end_user_id", "session_id",
			"model_alias", "provider", "upstream_model", "upstream_request_id",
			"is_stream", "status", "error_code", "http_status", "client_disconnected",
			"retry_count", "finish_reason",
			"input_tokens", "output_tokens", "total_tokens",
			"gateway_ttft_ms", "upstream_ttft_ms", "upstream_first_content_ms", "upstream_reasoning_first_ms",
			"total_duration_ms", "chunk_gap_avg_ms", "chunk_gap_max_ms",
			"input_price", "output_price", "cost", "tenant_id", "created_at",
			"token_id", "model_id", "provider_id", "price_version_id",
			"cached_input_tokens", "cache_write_tokens", "reasoning_tokens",
			"cached_input_cost", "cache_write_cost", "reasoning_cost", "usage_raw",
			"sort_strategy", "public_id", "requested_model",
		},
		pgx.CopyFromSlice(len(rows), func(i int) ([]any, error) {
			r := rows[i]
			return []any{
				r.RequestID, r.Protocol, ni(r.UserID), ni(r.EndUserID), nullStr(r.SessionID),
				r.ModelAlias, nullStr(r.Provider), nullStr(r.UpstreamModel), nullStr(r.UpstreamRequestID),
				r.IsStream, r.Status, nullStr(r.ErrorCode), nullInt(r.HTTPStatus), r.ClientDisconnected,
				r.RetryCount, nullStr(r.FinishReason),
				ni(r.InputTokens), ni(r.OutputTokens), ni(r.TotalTokens),
				ni(r.GatewayTTFTMs), ni(r.UpstreamTTFTMs), ni(r.UpstreamFirstContent), ni(r.UpstreamReasoningFirst),
				r.TotalDurationMs, ni(r.ChunkGapAvgMs), ni(r.ChunkGapMaxMs),
				nf(r.InputPrice), nf(r.OutputPrice), nf(r.Cost), nullStr(r.TenantID), r.CreatedAt,
				ni(r.TokenID), ni(r.ModelID), ni(r.ProviderID), ni(r.PriceVersionID),
				ni(r.CachedInputTokens), ni(r.CacheWriteTokens), ni(r.ReasoningTokens),
				nf(r.CachedInputCost), nf(r.CacheWriteCost), nf(r.ReasoningCost), nullRaw(r.UsageRaw),
				nullStr(r.SortStrategy), nullStr(r.PublicID), nullStr(r.RequestedModel),
			}, nil
		}),
	)
	if err != nil {
		return err
	}
	for _, r := range rows {
		if r.TokenID == nil {
			continue
		}
		_, _ = s.pool.Exec(ctx, `
			UPDATE tokens SET last_used_at=$2
			WHERE id=$1 AND (last_used_at IS NULL OR last_used_at < $2)
		`, *r.TokenID, r.CreatedAt)
	}
	return nil
}

func nullStr(s string) any {
	if s == "" {
		return nil
	}
	return s
}

func nullInt(n int) any {
	if n == 0 {
		return nil
	}
	return n
}

func ni(p *int64) any {
	if p == nil {
		return nil
	}
	return *p
}

func nf(p *float64) any {
	if p == nil {
		return nil
	}
	return *p
}

func nullRaw(b []byte) any {
	if len(b) == 0 {
		return nil
	}
	return b
}
