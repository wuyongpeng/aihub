package store

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
)

type ProviderName struct {
	ID   int64
	Name string
}

type SeriesPoint struct {
	Bucket    time.Time `json:"bucket"`
	Requests  int64     `json:"requests"`
	Errors    int64     `json:"errors"`
	ErrorRate *float64  `json:"error_rate"`
	AvgTTFT   *float64  `json:"avg_ttft_ms"`
}

type CostDay struct {
	Day    string  `json:"day"`
	Tokens int64   `json:"tokens"`
	Cost   float64 `json:"cost"`
}

func (s *PG) ListProviderNames(ctx context.Context) ([]ProviderName, error) {
	rows, err := s.pool.Query(ctx, `SELECT id, name FROM providers ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ProviderName
	for rows.Next() {
		var p ProviderName
		if err := rows.Scan(&p.ID, &p.Name); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	if out == nil {
		out = []ProviderName{}
	}
	return out, rows.Err()
}

func (s *PG) ProviderSeries(ctx context.Context, providerID int64, window string, now time.Time) ([]SeriesPoint, error) {
	trunc := "hour"
	span := 24 * time.Hour
	if window == "1h" {
		trunc = "minute"
		span = time.Hour
	}
	rows, err := s.pool.Query(ctx, `
		SELECT date_trunc($3, created_at),
		       COUNT(*),
		       COUNT(*) FILTER (WHERE status <> 'success'),
		       AVG(upstream_ttft_ms)::float8
		FROM usage_records
		WHERE provider_id=$1 AND created_at >= $2
		GROUP BY 1
		ORDER BY 1
	`, providerID, now.Add(-span), trunc)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []SeriesPoint
	for rows.Next() {
		var p SeriesPoint
		if err := rows.Scan(&p.Bucket, &p.Requests, &p.Errors, &p.AvgTTFT); err != nil {
			return nil, err
		}
		if p.Requests > 0 {
			rate := float64(p.Errors) / float64(p.Requests)
			p.ErrorRate = &rate
		}
		out = append(out, p)
	}
	if out == nil {
		out = []SeriesPoint{}
	}
	return out, rows.Err()
}

func (s *PG) CostTrend(ctx context.Context, userID int64, now time.Time) ([]CostDay, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT to_char(created_at AT TIME ZONE 'Asia/Shanghai', 'YYYY-MM-DD'),
		       COALESCE(SUM(total_tokens),0)::bigint,
		       COALESCE(SUM(cost),0)::float8
		FROM usage_records
		WHERE user_id=$1 AND created_at >= $2
		GROUP BY 1
		ORDER BY 1
	`, userID, now.Add(-14*24*time.Hour))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []CostDay
	for rows.Next() {
		var d CostDay
		if err := rows.Scan(&d.Day, &d.Tokens, &d.Cost); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	if out == nil {
		out = []CostDay{}
	}
	return out, rows.Err()
}

func (s *PG) EndUserAccount(ctx context.Context, id int64) (int64, error) {
	var userID int64
	err := s.pool.QueryRow(ctx, `SELECT user_id FROM end_users WHERE id=$1`, id).Scan(&userID)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, ErrNotFound
	}
	return userID, err
}

func (s *PG) ListSessionUsage(ctx context.Context, userID int64, sessionID string) ([]UsageRow, error) {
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
		WHERE u.user_id=$1 AND u.session_id=$2
		ORDER BY u.created_at ASC, u.id ASC
	`, userID, sessionID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []UsageRow
	for rows.Next() {
		row, err := scanUsage(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, row)
	}
	if out == nil {
		out = []UsageRow{}
	}
	return out, rows.Err()
}

type CatalogProvider struct {
	ID   int64
	Name string
}

type ProviderQuality struct {
	Requests int64
	Errors   int64
	AvgTTFT  *float64
}

func (s *PG) CatalogProviders(ctx context.Context, modelID int64) ([]CatalogProvider, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT DISTINCT p.id, p.name
		FROM model_routes r
		JOIN providers p ON p.id = r.provider_id
		WHERE r.model_id=$1 AND r.status='active' AND p.status='active'
		ORDER BY p.name
	`, modelID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []CatalogProvider
	for rows.Next() {
		var item CatalogProvider
		if err := rows.Scan(&item.ID, &item.Name); err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	if out == nil {
		out = []CatalogProvider{}
	}
	return out, rows.Err()
}

func (s *PG) ModelProviderQuality(ctx context.Context, modelID, providerID int64, since time.Time) (ProviderQuality, error) {
	var out ProviderQuality
	err := s.pool.QueryRow(ctx, `
		SELECT COUNT(*),
		       COUNT(*) FILTER (WHERE status <> 'success'),
		       AVG(upstream_ttft_ms)::float8
		FROM usage_records
		WHERE model_id=$1 AND provider_id=$2 AND created_at >= $3
	`, modelID, providerID, since).Scan(&out.Requests, &out.Errors, &out.AvgTTFT)
	return out, err
}
