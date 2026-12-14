package store

import (
	"context"
	"errors"
	"fmt"
	"time"

	"aihub/internal/cryptox"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

func (s *PG) AdminByUsername(ctx context.Context, username string) (int64, string, string, error) {
	var id int64
	var hash, role string
	err := s.pool.QueryRow(ctx, `SELECT id, password_hash, COALESCE(role, 'admin') FROM admin_users WHERE username=$1`, username).Scan(&id, &hash, &role)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, "", "", ErrNotFound
	}
	if role != "user" {
		role = "admin"
	}
	return id, hash, role, err
}

func (s *PG) CreateAdmin(ctx context.Context, username, hash string) error {
	role := "admin"
	if username == "user" {
		role = "user"
	}
	_, err := s.pool.Exec(ctx, `
		INSERT INTO admin_users (username, password_hash, role) VALUES ($1, $2, $3)
		ON CONFLICT (username) DO UPDATE SET password_hash = EXCLUDED.password_hash
	`, username, hash, role)
	return err
}

func (s *PG) RegisterUser(ctx context.Context, username, hash string) (int64, error) {
	var id int64
	err := s.pool.QueryRow(ctx, `
		INSERT INTO admin_users (username, password_hash, role) VALUES ($1, $2, 'user')
		RETURNING id
	`, username, hash).Scan(&id)
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			return 0, ErrConflict
		}
		return 0, err
	}
	return id, nil
}

func (s *PG) Overview(ctx context.Context, from, to time.Time, label string, userID *int64) (Overview, error) {
	out := Overview{Range: label, From: from, To: to, ByUser: []Bucket{}, ByModel: []Bucket{}, ByProtocol: []Bucket{}, ByError: []ErrorBucket{}}
	var avg, p95 *float64
	err := s.pool.QueryRow(ctx, `
		SELECT COUNT(*),
		       COUNT(*) FILTER (WHERE status = 'success'),
		       COALESCE(SUM(input_tokens), 0)::bigint,
		       COALESCE(SUM(output_tokens), 0)::bigint,
		       COALESCE(SUM(total_tokens), 0)::bigint,
		       COALESCE(SUM(cost), 0)::float8,
		       AVG(gateway_ttft_ms)::float8,
		       (percentile_cont(0.95) WITHIN GROUP (ORDER BY gateway_ttft_ms))::float8
		FROM usage_records
		WHERE created_at >= $1 AND created_at < $2
		  AND ($3::bigint IS NULL OR user_id = $3)
	`, from, to, userID).Scan(
		&out.Summary.Requests, &out.Summary.Success,
		&out.Summary.InputTokens, &out.Summary.OutputTokens, &out.Summary.TotalTokens,
		&out.Summary.Cost, &avg, &p95,
	)
	if err != nil {
		return Overview{}, err
	}
	if out.Summary.Requests > 0 {
		out.Summary.SuccessRate = float64(out.Summary.Success) / float64(out.Summary.Requests)
	}
	if avg != nil {
		out.Summary.AvgTTFTMs = *avg
	}
	if p95 != nil {
		out.Summary.P95TTFTMs = *p95
	}
	out.ByUser, err = s.buckets(ctx, `
		SELECT COALESCE(a.username, 'unknown'), COUNT(u.id),
		       COALESCE(SUM(u.total_tokens),0)::bigint, COALESCE(SUM(u.cost),0)::float8,
		       COUNT(*) FILTER (WHERE u.status='success')
		FROM usage_records u
		LEFT JOIN admin_users a ON a.id = u.user_id
		WHERE u.created_at >= $1 AND u.created_at < $2
		  AND ($3::bigint IS NULL OR u.user_id = $3)
		GROUP BY COALESCE(a.username, 'unknown')
		ORDER BY COUNT(u.id) DESC
	`, from, to, userID)
	if err != nil {
		return Overview{}, err
	}
	out.ByModel, err = s.buckets(ctx, `
		SELECT COALESCE(NULLIF(model_alias,''), 'unknown'), COUNT(*),
		       COALESCE(SUM(total_tokens),0)::bigint, COALESCE(SUM(cost),0)::float8,
		       COUNT(*) FILTER (WHERE status='success')
		FROM usage_records
		WHERE created_at >= $1 AND created_at < $2
		  AND ($3::bigint IS NULL OR user_id = $3)
		GROUP BY 1
		ORDER BY COUNT(*) DESC
	`, from, to, userID)
	if err != nil {
		return Overview{}, err
	}
	out.ByProtocol, err = s.buckets(ctx, `
		SELECT protocol, COUNT(*),
		       COALESCE(SUM(total_tokens),0)::bigint, COALESCE(SUM(cost),0)::float8,
		       COUNT(*) FILTER (WHERE status='success')
		FROM usage_records
		WHERE created_at >= $1 AND created_at < $2
		  AND ($3::bigint IS NULL OR user_id = $3)
		GROUP BY protocol
		ORDER BY COUNT(*) DESC
	`, from, to, userID)
	if err != nil {
		return Overview{}, err
	}
	rows, err := s.pool.Query(ctx, `
		SELECT COALESCE(error_code, 'unknown'), COUNT(*)
		FROM usage_records
		WHERE created_at >= $1 AND created_at < $2 AND status = 'error'
		  AND ($3::bigint IS NULL OR user_id = $3)
		GROUP BY 1
		ORDER BY COUNT(*) DESC
	`, from, to, userID)
	if err != nil {
		return Overview{}, err
	}
	defer rows.Close()
	for rows.Next() {
		var b ErrorBucket
		if err := rows.Scan(&b.Code, &b.Count); err != nil {
			return Overview{}, err
		}
		out.ByError = append(out.ByError, b)
	}
	if err := rows.Err(); err != nil {
		return Overview{}, err
	}
	return s.finishOverview(ctx, out, from, to, label, userID)
}

func (s *PG) buckets(ctx context.Context, q string, args ...any) ([]Bucket, error) {
	rows, err := s.pool.Query(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Bucket
	for rows.Next() {
		var b Bucket
		var success int64
		if err := rows.Scan(&b.Name, &b.Requests, &b.Tokens, &b.Cost, &success); err != nil {
			return nil, err
		}
		if b.Requests > 0 {
			b.SuccessRate = float64(success) / float64(b.Requests)
		}
		out = append(out, b)
	}
	if out == nil {
		out = []Bucket{}
	}
	return out, rows.Err()
}

func (s *PG) ListAccounts(ctx context.Context) ([]Account, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT id, username, role, status, rpm_limit, tpm_limit, tpd_limit, concurrency_limit, daily_spend_limit, total_spend_limit, COALESCE(email, ''), created_at
		FROM admin_users ORDER BY id
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Account
	for rows.Next() {
		a, err := scanAccount(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if out == nil {
		out = []Account{}
	}
	if err := s.attachAccountStats(ctx, out); err != nil {
		return nil, err
	}
	return out, nil
}

func scanAccount(row pgx.Row) (Account, error) {
	var a Account
	err := row.Scan(&a.ID, &a.Username, &a.Role, &a.Status, &a.RPMLimit, &a.TPMLimit, &a.TPDLimit, &a.Concurrency, &a.DailySpend, &a.TotalSpend, &a.Email, &a.CreatedAt)
	return a, err
}

func (s *PG) GetAccount(ctx context.Context, id int64) (Account, error) {
	a, err := scanAccount(s.pool.QueryRow(ctx, `
		SELECT id, username, role, status, rpm_limit, tpm_limit, tpd_limit, concurrency_limit, daily_spend_limit, total_spend_limit, COALESCE(email, ''), created_at
		FROM admin_users WHERE id=$1
	`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return Account{}, ErrNotFound
	}
	return a, err
}

func (s *PG) AccountID(ctx context.Context, username string) (int64, error) {
	var id int64
	err := s.pool.QueryRow(ctx, `SELECT id FROM admin_users WHERE username=$1`, username).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, ErrNotFound
	}
	return id, err
}

func (s *PG) UpdateAccount(ctx context.Context, a Account) (Account, error) {
	if a.Status == "" {
		a.Status = "active"
	}
	got, err := scanAccount(s.pool.QueryRow(ctx, `
		UPDATE admin_users
		SET status=$2, rpm_limit=$3, tpm_limit=$4, tpd_limit=$5, concurrency_limit=$6, daily_spend_limit=$7, total_spend_limit=$8
		WHERE id=$1
		RETURNING id, username, role, status, rpm_limit, tpm_limit, tpd_limit, concurrency_limit, daily_spend_limit, total_spend_limit, COALESCE(email, ''), created_at
	`, a.ID, a.Status, a.RPMLimit, a.TPMLimit, a.TPDLimit, a.Concurrency, a.DailySpend, a.TotalSpend))
	if errors.Is(err, pgx.ErrNoRows) {
		return Account{}, ErrNotFound
	}
	return got, err
}

func (s *PG) ListTokens(ctx context.Context, userID int64) ([]Token, error) {
	return s.ListTokensFiltered(ctx, &userID, "")
}

func (s *PG) InsertToken(ctx context.Context, userID int64, name, prefix, hash string) (Token, error) {
	return s.InsertTokenFull(ctx, userID, name, prefix, hash, "all", nil, nil)
}

func (s *PG) RevokeToken(ctx context.Context, id int64) error {
	tag, err := s.pool.Exec(ctx, `
		UPDATE tokens SET status='revoked', revoked_at=now() WHERE id=$1 AND status='active'
	`, id)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *PG) ListEndUsers(ctx context.Context, userID *int64, q string) ([]EndUserRow, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT e.id, e.user_id, COALESCE(a.username,''), e.external_user_id, e.created_at,
		       COUNT(u.id),
		       COALESCE(SUM(u.input_tokens),0)::bigint, COALESCE(SUM(u.output_tokens),0)::bigint, COALESCE(SUM(u.total_tokens),0)::bigint,
		       COALESCE(SUM(u.cost),0)::float8,
		       MIN(u.created_at), MAX(u.created_at),
		       (SELECT COUNT(*) FROM sessions s WHERE s.end_user_id = e.id)
		FROM end_users e
		JOIN admin_users a ON a.id = e.user_id
		LEFT JOIN usage_records u ON u.end_user_id = e.id
		WHERE ($1::bigint IS NULL OR e.user_id=$1) AND ($2='' OR e.external_user_id ILIKE '%' || $2 || '%')
		GROUP BY e.id, a.username
		ORDER BY COUNT(u.id) DESC, e.id
		LIMIT 200
	`, userID, q)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []EndUserRow
	for rows.Next() {
		var e EndUserRow
		if err := rows.Scan(&e.ID, &e.UserID, &e.Username, &e.ExternalUserID, &e.CreatedAt, &e.Requests, &e.InputTokens, &e.OutputTokens, &e.TotalTokens, &e.Cost, &e.FirstSeenAt, &e.LastSeenAt, &e.SessionCount); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	if out == nil {
		out = []EndUserRow{}
	}
	return out, rows.Err()
}

func (s *PG) ListSessions(ctx context.Context, endUserID int64) ([]SessionRow, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT s.id, s.user_id, s.end_user_id, s.external_session_id, s.first_seen_at, s.last_seen_at,
		       COUNT(u.id), COALESCE(SUM(u.total_tokens),0)::bigint, COALESCE(SUM(u.cost),0)::float8
		FROM sessions s
		LEFT JOIN usage_records u
		  ON u.user_id = s.user_id AND u.session_id = s.external_session_id
		WHERE s.end_user_id=$1
		GROUP BY s.id
		ORDER BY s.last_seen_at DESC
	`, endUserID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []SessionRow
	for rows.Next() {
		var row SessionRow
		if err := rows.Scan(&row.ID, &row.UserID, &row.EndUserID, &row.ExternalSessionID, &row.FirstSeenAt, &row.LastSeenAt, &row.Requests, &row.TotalTokens, &row.Cost); err != nil {
			return nil, err
		}
		out = append(out, row)
	}
	if out == nil {
		out = []SessionRow{}
	}
	return out, rows.Err()
}

func (s *PG) ListAccountSessions(ctx context.Context, userID *int64) ([]SessionRow, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT s.id, s.user_id, s.end_user_id, s.external_session_id, s.first_seen_at, s.last_seen_at,
		       COUNT(u.id), COALESCE(SUM(u.total_tokens),0)::bigint, COALESCE(SUM(u.cost),0)::float8,
		       COALESCE(a.username, '')
		FROM sessions s
		LEFT JOIN admin_users a ON a.id = s.user_id
		LEFT JOIN usage_records u
		  ON u.user_id = s.user_id AND u.session_id = s.external_session_id
		WHERE ($1::bigint IS NULL OR s.user_id=$1)
		GROUP BY s.id, a.username
		ORDER BY s.last_seen_at DESC
		LIMIT 200
	`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []SessionRow
	for rows.Next() {
		var row SessionRow
		if err := rows.Scan(&row.ID, &row.UserID, &row.EndUserID, &row.ExternalSessionID, &row.FirstSeenAt, &row.LastSeenAt, &row.Requests, &row.TotalTokens, &row.Cost, &row.Username); err != nil {
			return nil, err
		}
		out = append(out, row)
	}
	if out == nil {
		out = []SessionRow{}
	}
	return out, rows.Err()
}

func (s *PG) GetSession(ctx context.Context, id int64) (SessionRow, error) {
	var row SessionRow
	err := s.pool.QueryRow(ctx, `
		SELECT id, user_id, end_user_id, external_session_id, first_seen_at, last_seen_at, 0, 0, 0
		FROM sessions WHERE id=$1
	`, id).Scan(&row.ID, &row.UserID, &row.EndUserID, &row.ExternalSessionID, &row.FirstSeenAt, &row.LastSeenAt, &row.Requests, &row.TotalTokens, &row.Cost)
	if errors.Is(err, pgx.ErrNoRows) {
		return SessionRow{}, ErrNotFound
	}
	return row, err
}

func (s *PG) ListProviders(ctx context.Context) ([]Provider, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT id, name, slug, protocol_family, supports_responses, supported_endpoints, base_url, path_prefix, upstream_key_enc,
		       timeout_first_byte_ms, timeout_idle_ms, timeout_total_ms, status
		FROM providers ORDER BY id
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Provider
	for rows.Next() {
		p, err := scanProvider(s.box, rows)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	if out == nil {
		out = []Provider{}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	counts := map[int64]int64{}
	crows, err := s.pool.Query(ctx, `SELECT provider_id, COUNT(DISTINCT model_id) FROM model_routes GROUP BY provider_id`)
	if err != nil {
		return nil, err
	}
	defer crows.Close()
	for crows.Next() {
		var id, n int64
		if err := crows.Scan(&id, &n); err != nil {
			return nil, err
		}
		counts[id] = n
	}
	for i := range out {
		out[i].ModelCount = counts[out[i].ID]
	}
	return out, crows.Err()
}

func scanProvider(box *cryptox.Box, row pgx.Row) (Provider, error) {
	var p Provider
	var enc []byte
	err := row.Scan(&p.ID, &p.Name, &p.Slug, &p.ProtocolFamily, &p.SupportsResponses, &p.SupportedEndpoints, &p.BaseURL, &p.PathPrefix, &enc, &p.TimeoutFirstByteMs, &p.TimeoutIdleMs, &p.TimeoutTotalMs, &p.Status)
	if err != nil {
		return Provider{}, err
	}
	if p.PathPrefix == "" {
		p.PathPrefix = DefaultPathPrefix
	}
	plain := ""
	if box != nil && len(enc) > 0 {
		plain, _ = box.Open(enc)
	}
	p.UpstreamKeyMasked = cryptox.Mask(plain)
	p.TimeoutFirstByteS = p.TimeoutFirstByteMs / 1000
	p.TimeoutIdleS = p.TimeoutIdleMs / 1000
	p.TimeoutTotalS = p.TimeoutTotalMs / 1000
	if p.SupportedEndpoints == nil {
		p.SupportedEndpoints = []string{}
	}
	return p, nil
}

func (s *PG) CreateProvider(ctx context.Context, in ProviderInput) (Provider, error) {
	if in.UpstreamKey == "" {
		return Provider{}, fmt.Errorf("api key is required")
	}
	enc, err := s.box.Seal(in.UpstreamKey)
	if err != nil {
		return Provider{}, err
	}
	if in.Status == "" {
		in.Status = "active"
	}
	p, err := scanProvider(s.box, s.pool.QueryRow(ctx, `
		INSERT INTO providers (name, slug, protocol_family, supports_responses, supported_endpoints, base_url, path_prefix, upstream_key_enc,
			timeout_first_byte_ms, timeout_idle_ms, timeout_total_ms, status)
		VALUES ($1,$12,$2,$3,$4,$5,$7,$6,$8,$9,$10,$11)
		RETURNING id, name, slug, protocol_family, supports_responses, supported_endpoints, base_url, path_prefix, upstream_key_enc,
		          timeout_first_byte_ms, timeout_idle_ms, timeout_total_ms, status
	`, in.Name, in.ProtocolFamily, in.SupportsResponses, in.SupportedEndpoints, in.BaseURL, enc, in.PathPrefix, in.TimeoutFirstByteMs, in.TimeoutIdleMs, in.TimeoutTotalMs, in.Status, s.availableSlug(ctx, ProviderSlugFor(in.Name, in.BaseURL), 0)))
	return p, err
}

func (s *PG) UpdateProvider(ctx context.Context, id int64, in ProviderInput) (Provider, error) {
	var enc []byte
	err := s.pool.QueryRow(ctx, `SELECT upstream_key_enc FROM providers WHERE id=$1`, id).Scan(&enc)
	if errors.Is(err, pgx.ErrNoRows) {
		return Provider{}, ErrNotFound
	}
	if err != nil {
		return Provider{}, err
	}
	if in.UpstreamKey != "" {
		enc, err = s.box.Seal(in.UpstreamKey)
		if err != nil {
			return Provider{}, err
		}
	}
	if in.Status == "" {
		in.Status = "active"
	}
	p, err := scanProvider(s.box, s.pool.QueryRow(ctx, `
		UPDATE providers
		SET name=$2, protocol_family=$3, supports_responses=$4, supported_endpoints=$5, base_url=$6, path_prefix=$8, upstream_key_enc=$7,
		    timeout_first_byte_ms=$9, timeout_idle_ms=$10, timeout_total_ms=$11, status=$12, updated_at=now()
		WHERE id=$1
		RETURNING id, name, slug, protocol_family, supports_responses, supported_endpoints, base_url, path_prefix, upstream_key_enc,
		          timeout_first_byte_ms, timeout_idle_ms, timeout_total_ms, status
	`, id, in.Name, in.ProtocolFamily, in.SupportsResponses, in.SupportedEndpoints, in.BaseURL, enc, in.PathPrefix, in.TimeoutFirstByteMs, in.TimeoutIdleMs, in.TimeoutTotalMs, in.Status))
	if errors.Is(err, pgx.ErrNoRows) {
		return Provider{}, ErrNotFound
	}
	return p, err
}

func (s *PG) SetProviderProtocol(ctx context.Context, id int64, family string, endpoints []string) error {
	supports := false
	for _, ep := range endpoints {
		if ep == "responses" {
			supports = true
		}
	}
	tag, err := s.pool.Exec(ctx, `
		UPDATE providers SET protocol_family=$2, supports_responses=$3, supported_endpoints=$4, updated_at=now()
		WHERE id=$1
	`, id, family, supports, endpoints)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *PG) ArchiveProvider(ctx context.Context, id int64) error {
	tag, err := s.pool.Exec(ctx, `UPDATE providers SET status='archived', updated_at=now() WHERE id=$1`, id)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *PG) ListAdminModels(ctx context.Context) ([]Model, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT m.id, m.alias, COALESCE(m.public_id, m.alias), m.provider_id, COALESCE(p.slug, ''),
		       COALESCE(m.upstream_model, ''), COALESCE(m.vendor, ''), COALESCE(m.model_name, ''),
		       COALESCE(NULLIF(m.display_name, ''), m.alias), m.client_protocols, m.status,
		       c.input_cost, c.output_cost, c.cached_input_cost, COALESCE(c.currency, ''), COALESCE(c.source, ''), COALESCE(c.unit, 'per_million_tokens'),
		       EXISTS (SELECT 1 FROM model_migration_diffs d WHERE d.model_id = m.id)
		FROM models m
		LEFT JOIN providers p ON p.id = m.provider_id
		LEFT JOIN model_upstream_costs c ON c.model_id = m.id
		ORDER BY m.id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Model
	for rows.Next() {
		var m Model
		if err := rows.Scan(&m.ID, &m.Alias, &m.PublicID, &m.ProviderID, &m.ProviderSlug, &m.UpstreamModel, &m.Vendor, &m.ModelName, &m.DisplayName, &m.ClientProtocols, &m.Status, &m.InputCost, &m.OutputCost, &m.CachedInputCost, &m.CostCurrency, &m.CostSource, &m.CostUnit, &m.Unsplit); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for i := range out {
		routes, err := s.routesOf(ctx, out[i].ID)
		if err != nil {
			return nil, err
		}
		prices, err := s.ListPrices(ctx, out[i].ID)
		if err != nil {
			return nil, err
		}
		out[i].Routes = routes
		out[i].Prices = prices
		out[i].ProviderCount = len(routes)
		now := time.Now()
		for _, price := range prices {
			if price.EffectiveAt.After(now) {
				continue
			}
			if price.EffectiveUntil != nil && !price.EffectiveUntil.After(now) {
				continue
			}
			in := price.InputPrice
			outp := price.OutputPrice
			out[i].InputPrice = &in
			out[i].OutputPrice = &outp
			break
		}
	}
	if out == nil {
		out = []Model{}
	}
	return out, nil
}

func (s *PG) routesOf(ctx context.Context, modelID int64) ([]ModelRoute, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT r.id, r.provider_id, p.name, r.upstream_model, r.priority, r.status
		FROM model_routes r JOIN providers p ON p.id = r.provider_id
		WHERE r.model_id=$1 ORDER BY r.priority, r.id
	`, modelID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ModelRoute
	for rows.Next() {
		var r ModelRoute
		if err := rows.Scan(&r.ID, &r.ProviderID, &r.ProviderName, &r.UpstreamModel, &r.Priority, &r.Status); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	if out == nil {
		out = []ModelRoute{}
	}
	return out, rows.Err()
}

func (s *PG) CreateModel(ctx context.Context, in ModelInput) (Model, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Model{}, err
	}
	defer tx.Rollback(ctx)
	if in.Status == "" {
		in.Status = "disabled"
	}
	if in.Status == "enabled" {
		in.Status = "active"
	}
	var id int64
	err = tx.QueryRow(ctx, `
		INSERT INTO models (alias, client_protocols, status) VALUES ($1,$2,$3) RETURNING id
	`, in.Alias, in.ClientProtocols, in.Status).Scan(&id)
	if err != nil {
		return Model{}, err
	}
	if err := insertRoutes(ctx, tx, id, in.Routes); err != nil {
		return Model{}, err
	}
	if err := bindModelIdentity(ctx, tx, id, in); err != nil {
		return Model{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return Model{}, err
	}
	return s.getModel(ctx, id)
}

func (s *PG) UpdateModel(ctx context.Context, id int64, in ModelInput) (Model, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Model{}, err
	}
	defer tx.Rollback(ctx)
	if in.Status == "enabled" {
		in.Status = "active"
	}
	display := in.DisplayName
	if display == "" {
		display = in.Alias
	}
	tag, err := tx.Exec(ctx, `
		UPDATE models SET alias=$2, client_protocols=$3, status=$4, display_name=$5, updated_at=now() WHERE id=$1
	`, id, in.Alias, in.ClientProtocols, in.Status, display)
	if err != nil {
		return Model{}, err
	}
	if tag.RowsAffected() == 0 {
		return Model{}, ErrNotFound
	}
	if len(in.Routes) > 0 {
		if _, err := tx.Exec(ctx, `DELETE FROM model_routes WHERE model_id=$1`, id); err != nil {
			return Model{}, err
		}
		if err := insertRoutes(ctx, tx, id, in.Routes); err != nil {
			return Model{}, err
		}
		if err := bindModelIdentity(ctx, tx, id, in); err != nil {
			return Model{}, err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return Model{}, err
	}
	return s.getModel(ctx, id)
}

func insertRoutes(ctx context.Context, tx pgx.Tx, modelID int64, routes []ModelRoute) error {
	for _, r := range routes {
		if r.Status == "" {
			r.Status = "active"
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO model_routes (model_id, provider_id, upstream_model, priority, status)
			VALUES ($1,$2,$3,$4,$5)
		`, modelID, r.ProviderID, r.UpstreamModel, r.Priority, r.Status); err != nil {
			return err
		}
	}
	return nil
}

func (s *PG) ArchiveModel(ctx context.Context, id int64) error {
	tag, err := s.pool.Exec(ctx, `UPDATE models SET status='archived', updated_at=now() WHERE id=$1`, id)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *PG) getModel(ctx context.Context, id int64) (Model, error) {
	var m Model
	err := s.pool.QueryRow(ctx, `
		SELECT m.id, m.alias, COALESCE(m.public_id, m.alias), m.provider_id, COALESCE(m.upstream_model, ''),
		       COALESCE(m.vendor, ''), COALESCE(m.model_name, ''), COALESCE(NULLIF(m.display_name, ''), m.alias),
		       m.client_protocols, m.status
		FROM models m WHERE m.id=$1
	`, id).Scan(&m.ID, &m.Alias, &m.PublicID, &m.ProviderID, &m.UpstreamModel, &m.Vendor, &m.ModelName, &m.DisplayName, &m.ClientProtocols, &m.Status)
	if errors.Is(err, pgx.ErrNoRows) {
		return Model{}, ErrNotFound
	}
	if err != nil {
		return Model{}, err
	}
	m.Routes, err = s.routesOf(ctx, id)
	if err != nil {
		return Model{}, err
	}
	m.Prices, err = s.ListPrices(ctx, id)
	return m, err
}

func (s *PG) ListPrices(ctx context.Context, modelID int64) ([]ModelPrice, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT id, input_price, output_price, cached_input_price, cache_write_price, reasoning_price,
		       currency, effective_at, effective_until, created_by
		FROM model_prices
		WHERE model_id=$1 ORDER BY effective_at DESC
	`, modelID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ModelPrice
	for rows.Next() {
		var p ModelPrice
		if err := rows.Scan(&p.ID, &p.InputPrice, &p.OutputPrice, &p.CachedInputPrice, &p.CacheWritePrice, &p.ReasoningPrice, &p.Currency, &p.EffectiveAt, &p.EffectiveUntil, &p.CreatedBy); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	if out == nil {
		out = []ModelPrice{}
	}
	return out, rows.Err()
}

func (s *PG) AddPrice(ctx context.Context, modelID int64, in ModelPrice) (ModelPrice, error) {
	if in.EffectiveAt.IsZero() {
		in.EffectiveAt = time.Now()
	}
	if in.Currency == "" {
		in.Currency = "CNY"
	}
	existing, err := s.ListPrices(ctx, modelID)
	if err != nil {
		return ModelPrice{}, err
	}
	for _, old := range existing {
		until := old.EffectiveUntil
		if PeriodsOverlap(in.EffectiveAt, in.EffectiveUntil, old.EffectiveAt, until) {
			return ModelPrice{}, ErrOverlap
		}
	}
	var p ModelPrice
	err = s.pool.QueryRow(ctx, `
		INSERT INTO model_prices (model_id, input_price, output_price, cached_input_price, cache_write_price, reasoning_price, currency, effective_at, effective_until, created_by)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)
		RETURNING id, input_price, output_price, cached_input_price, cache_write_price, reasoning_price, currency, effective_at, effective_until, created_by
	`, modelID, in.InputPrice, in.OutputPrice, in.CachedInputPrice, in.CacheWritePrice, in.ReasoningPrice, in.Currency, in.EffectiveAt, in.EffectiveUntil, in.CreatedBy).Scan(
		&p.ID, &p.InputPrice, &p.OutputPrice, &p.CachedInputPrice, &p.CacheWritePrice, &p.ReasoningPrice, &p.Currency, &p.EffectiveAt, &p.EffectiveUntil, &p.CreatedBy,
	)
	return p, err
}

func (s *PG) ListUsage(ctx context.Context, f UsageFilter) ([]UsageRow, int64, error) {
	if f.Limit <= 0 || f.Limit > 100 {
		f.Limit = 20
	}
	if f.Offset < 0 {
		f.Offset = 0
	}
	where, args := usageWhere(f)
	var total int64
	if err := s.pool.QueryRow(ctx, `SELECT COUNT(*) FROM usage_records u `+where, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	qargs := append(append([]any{}, args...), f.Limit, f.Offset)
	rows, err := s.pool.Query(ctx, `
		SELECT u.id, u.request_id, u.protocol, u.user_id, COALESCE(a.username,''),
		       u.end_user_id, COALESCE(e.external_user_id,''), u.session_id, u.model_alias,
		       u.provider, u.upstream_model, u.upstream_request_id, u.is_stream, u.status, u.error_code,
		       u.http_status, u.client_disconnected, u.retry_count, u.finish_reason,
		       u.input_tokens, u.output_tokens, u.total_tokens,
		       u.gateway_ttft_ms, u.upstream_ttft_ms, u.upstream_first_content_ms,
		       u.total_duration_ms, u.chunk_gap_avg_ms, u.chunk_gap_max_ms,
		       u.input_price, u.output_price, u.cost,
		       u.cached_input_tokens, u.cache_write_tokens, u.reasoning_tokens,
		       u.cached_input_cost, u.cache_write_cost, u.reasoning_cost,
		       u.price_version_id, u.token_id, u.model_id, u.provider_id, u.usage_raw, u.sort_strategy,
		       u.tenant_id, u.created_at, COALESCE(u.public_id, ''), COALESCE(u.requested_model, '')
		FROM usage_records u
		LEFT JOIN admin_users a ON a.id = u.user_id
		LEFT JOIN end_users e ON e.id = u.end_user_id
		`+where+`
		ORDER BY u.created_at DESC, u.id DESC
		LIMIT $`+fmt.Sprint(len(args)+1)+` OFFSET $`+fmt.Sprint(len(args)+2), qargs...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	var out []UsageRow
	for rows.Next() {
		row, err := scanUsage(rows)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, row)
	}
	if out == nil {
		out = []UsageRow{}
	}
	return out, total, rows.Err()
}

func (s *PG) GetUsage(ctx context.Context, id int64) (UsageRow, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT u.id, u.request_id, u.protocol, u.user_id, COALESCE(a.username,''),
		       u.end_user_id, COALESCE(e.external_user_id,''), u.session_id, u.model_alias,
		       u.provider, u.upstream_model, u.upstream_request_id, u.is_stream, u.status, u.error_code,
		       u.http_status, u.client_disconnected, u.retry_count, u.finish_reason,
		       u.input_tokens, u.output_tokens, u.total_tokens,
		       u.gateway_ttft_ms, u.upstream_ttft_ms, u.upstream_first_content_ms,
		       u.total_duration_ms, u.chunk_gap_avg_ms, u.chunk_gap_max_ms,
		       u.input_price, u.output_price, u.cost,
		       u.cached_input_tokens, u.cache_write_tokens, u.reasoning_tokens,
		       u.cached_input_cost, u.cache_write_cost, u.reasoning_cost,
		       u.price_version_id, u.token_id, u.model_id, u.provider_id, u.usage_raw, u.sort_strategy,
		       u.tenant_id, u.created_at, COALESCE(u.public_id, ''), COALESCE(u.requested_model, '')
		FROM usage_records u
		LEFT JOIN admin_users a ON a.id = u.user_id
		LEFT JOIN end_users e ON e.id = u.end_user_id
		WHERE u.id=$1
	`, id)
	if err != nil {
		return UsageRow{}, err
	}
	defer rows.Close()
	if !rows.Next() {
		return UsageRow{}, ErrNotFound
	}
	return scanUsage(rows)
}

func scanUsage(row pgx.Row) (UsageRow, error) {
	var u UsageRow
	err := row.Scan(
		&u.ID, &u.RequestID, &u.Protocol, &u.UserID, &u.Username,
		&u.EndUserID, &u.ExternalUserID, &u.SessionID, &u.ModelAlias,
		&u.Provider, &u.UpstreamModel, &u.UpstreamRequestID, &u.IsStream, &u.Status, &u.ErrorCode,
		&u.HTTPStatus, &u.ClientDisconnected, &u.RetryCount, &u.FinishReason,
		&u.InputTokens, &u.OutputTokens, &u.TotalTokens,
		&u.GatewayTTFTMs, &u.UpstreamTTFTMs, &u.UpstreamFirstContent,
		&u.TotalDurationMs, &u.ChunkGapAvgMs, &u.ChunkGapMaxMs,
		&u.InputPrice, &u.OutputPrice, &u.Cost,
		&u.CachedInputTokens, &u.CacheWriteTokens, &u.ReasoningTokens,
		&u.CachedInputCost, &u.CacheWriteCost, &u.ReasoningCost,
		&u.PriceVersionID, &u.TokenID, &u.ModelID, &u.ProviderID, &u.UsageRaw, &u.SortStrategy,
		&u.TenantID, &u.CreatedAt, &u.PublicID, &u.RequestedModel,
	)
	return u, err
}

func usageWhere(f UsageFilter) (string, []any) {
	clauses := []string{"TRUE"}
	var args []any
	add := func(expr string, v any) {
		args = append(args, v)
		clauses = append(clauses, fmt.Sprintf(expr, len(args)))
	}
	if f.UserID != nil {
		add("u.user_id = $%d", *f.UserID)
	}
	if f.EndUserID != nil {
		add("u.end_user_id = $%d", *f.EndUserID)
	}
	if f.SessionID != "" {
		add("u.session_id = $%d", f.SessionID)
	}
	if f.ModelAlias != "" {
		add("u.model_alias = $%d", f.ModelAlias)
	}
	if f.Provider != "" {
		add("u.provider = $%d", f.Provider)
	}
	if f.Protocol != "" {
		add("u.protocol = $%d", f.Protocol)
	}
	if f.Status != "" {
		add("u.status = $%d", f.Status)
	}
	if f.From != nil {
		add("u.created_at >= $%d", *f.From)
	}
	if f.To != nil {
		add("u.created_at < $%d", *f.To)
	}
	return "WHERE " + joinClauses(clauses), args
}

func joinClauses(c []string) string {
	out := c[0]
	for _, s := range c[1:] {
		out += " AND " + s
	}
	return out
}
