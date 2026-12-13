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
		SELECT a.id, a.name, a.tenant_id, k.id
		FROM api_keys k
		JOIN applications a ON a.id = k.application_id
		WHERE k.key_hash = $1 AND k.status = 'active' AND a.status = 'active'
	`, keyHash).Scan(&p.ApplicationID, &p.Name, &tenant, &p.KeyID)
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

func (s *PG) UpsertEndUser(ctx context.Context, appID int64, externalID string) (int64, error) {
	var id int64
	err := s.pool.QueryRow(ctx, `
		INSERT INTO end_users (application_id, external_user_id)
		VALUES ($1, $2)
		ON CONFLICT (application_id, external_user_id)
		DO UPDATE SET external_user_id = EXCLUDED.external_user_id
		RETURNING id
	`, appID, externalID).Scan(&id)
	return id, err
}

func (s *PG) UpsertSession(ctx context.Context, appID int64, endUserID *int64, externalSessionID string) error {
	_, err := s.pool.Exec(ctx, `
		INSERT INTO sessions (application_id, end_user_id, external_session_id)
		VALUES ($1, $2, $3)
		ON CONFLICT (application_id, external_session_id)
		DO UPDATE SET last_seen_at = now(),
		              end_user_id = COALESCE(EXCLUDED.end_user_id, sessions.end_user_id)
	`, appID, endUserID, externalSessionID)
	return err
}

func (s *PG) ResolveModel(ctx context.Context, alias string) (*ResolvedModel, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT m.id, m.alias, m.client_protocols,
		       r.provider_id, p.name, p.protocol_family, p.supports_responses, p.base_url, p.api_key_enc,
		       r.upstream_model, r.priority,
		       p.timeout_first_byte_ms, p.timeout_idle_ms, p.timeout_total_ms
		FROM models m
		JOIN model_routes r ON r.model_id = m.id AND r.status = 'active'
		JOIN model_providers p ON p.id = r.provider_id AND p.status = 'active'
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
			id, providerID          int64
			al, pname, family, base string
			upstream                string
			protocols               []string
			supports                bool
			enc                     []byte
			priority                int
			fb, idle, total         int
		)
		if err := rows.Scan(&id, &al, &protocols, &providerID, &pname, &family, &supports, &base, &enc, &upstream, &priority, &fb, &idle, &total); err != nil {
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
		out.Routes = append(out.Routes, Route{
			ProviderID:        providerID,
			ProviderName:      pname,
			ProtocolFamily:    family,
			SupportsResponses: supports,
			BaseURL:           base,
			APIKey:            key,
			UpstreamModel:     upstream,
			Priority:          priority,
			FirstByte:         time.Duration(fb) * time.Millisecond,
			Idle:              time.Duration(idle) * time.Millisecond,
			Total:             time.Duration(total) * time.Millisecond,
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
	rows, err := s.pool.Query(ctx, `SELECT alias FROM models WHERE status='active' ORDER BY alias`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []PublicModel
	for rows.Next() {
		var alias string
		if err := rows.Scan(&alias); err != nil {
			return nil, err
		}
		out = append(out, PublicModel{ID: alias, OwnedBy: "aihub"})
	}
	return out, rows.Err()
}

func (s *PG) CurrentPrice(ctx context.Context, modelID int64, at time.Time) (Price, bool, error) {
	var p Price
	err := s.pool.QueryRow(ctx, `
		SELECT input_price, output_price
		FROM model_prices
		WHERE model_id=$1 AND effective_at <= $2
		ORDER BY effective_at DESC
		LIMIT 1
	`, modelID, at).Scan(&p.Input, &p.Output)
	if err == pgx.ErrNoRows {
		return Price{}, false, nil
	}
	if err != nil {
		return Price{}, false, err
	}
	return p, true, nil
}

func (s *PG) Limits(ctx context.Context, appID int64) (Limits, error) {
	var l Limits
	err := s.pool.QueryRow(ctx, `
		SELECT rpm_limit, tpm_limit, concurrency_limit FROM applications WHERE id=$1
	`, appID).Scan(&l.RPM, &l.TPM, &l.Concurrency)
	if err == pgx.ErrNoRows {
		return Limits{}, ErrNotFound
	}
	return l, err
}

func (s *PG) InsertUsage(ctx context.Context, rows []usage.Record) error {
	if len(rows) == 0 {
		return nil
	}
	_, err := s.pool.CopyFrom(ctx,
		pgx.Identifier{"usage_records"},
		[]string{
			"request_id", "protocol", "application_id", "end_user_id", "session_id",
			"model_alias", "provider", "upstream_model", "upstream_request_id",
			"is_stream", "status", "error_code", "http_status", "client_disconnected",
			"retry_count", "finish_reason",
			"input_tokens", "output_tokens", "total_tokens",
			"gateway_ttft_ms", "upstream_ttft_ms", "upstream_first_content_ms",
			"total_duration_ms", "chunk_gap_avg_ms", "chunk_gap_max_ms",
			"input_price", "output_price", "cost", "tenant_id", "created_at",
		},
		pgx.CopyFromSlice(len(rows), func(i int) ([]any, error) {
			r := rows[i]
			return []any{
				r.RequestID, r.Protocol, ni(r.ApplicationID), ni(r.EndUserID), nullStr(r.SessionID),
				r.ModelAlias, nullStr(r.Provider), nullStr(r.UpstreamModel), nullStr(r.UpstreamRequestID),
				r.IsStream, r.Status, nullStr(r.ErrorCode), nullInt(r.HTTPStatus), r.ClientDisconnected,
				r.RetryCount, nullStr(r.FinishReason),
				ni(r.InputTokens), ni(r.OutputTokens), ni(r.TotalTokens),
				ni(r.GatewayTTFTMs), ni(r.UpstreamTTFTMs), ni(r.UpstreamFirstContent),
				r.TotalDurationMs, ni(r.ChunkGapAvgMs), ni(r.ChunkGapMaxMs),
				nf(r.InputPrice), nf(r.OutputPrice), nf(r.Cost), nullStr(r.TenantID), r.CreatedAt,
			}, nil
		}),
	)
	return err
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
