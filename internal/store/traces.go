package store

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"aihub/internal/usage"

	"github.com/jackc/pgx/v5"
)

type TraceRow struct {
	RequestID     string
	UserID        *int64
	TokenID       *int64
	Status        string
	ErrorCode     string
	Provider      string
	UpstreamModel string
	UpstreamError string
	Stages        []usage.Stage
	Attempts      []usage.Attempt
	Latency       usage.LatencySplit
	Stream        *usage.StreamRhythm
	Conversion    *usage.Conversion
	CreatedAt     time.Time
}

func (s *PG) InsertTraces(ctx context.Context, rows []usage.Record) error {
	for _, row := range rows {
		if row.Trace == nil || row.Trace.RequestID == "" {
			continue
		}
		raw, err := json.Marshal(map[string]any{
			"stages": row.Trace.Stages, "attempts": row.Trace.Attempts, "latency": row.Trace.Latency,
			"stream": row.Trace.Stream, "upstream_error": row.Trace.UpstreamError, "conversion": row.Trace.Conversion,
		})
		if err != nil {
			return err
		}
		created := row.Trace.CreatedAt
		if created.IsZero() {
			created = row.CreatedAt
		}
		_, err = s.pool.Exec(ctx, `
			INSERT INTO request_traces (request_id, user_id, token_id, status, error_code, provider, upstream_model, stages, created_at)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9)
			ON CONFLICT (request_id) DO UPDATE SET
			  user_id=EXCLUDED.user_id, token_id=EXCLUDED.token_id, status=EXCLUDED.status,
			  error_code=EXCLUDED.error_code, provider=EXCLUDED.provider, upstream_model=EXCLUDED.upstream_model,
			  stages=EXCLUDED.stages, created_at=EXCLUDED.created_at
			-- request_id 由客户端提供。只允许没有账号的记录被认领，或同一账号覆盖自己的记录，
			-- 否则任何知道 request_id 的人都能改写别人的调用链。
			WHERE request_traces.user_id IS NULL OR request_traces.user_id = EXCLUDED.user_id
		`, row.Trace.RequestID, row.Trace.UserID, row.Trace.TokenID, row.Trace.Status, row.Trace.ErrorCode, row.Trace.Provider, row.Trace.UpstreamModel, raw, created)
		if err != nil {
			return err
		}
	}
	_, err := s.pool.Exec(ctx, `DELETE FROM request_traces WHERE created_at < now() - interval '30 days'`)
	return err
}

func (s *PG) GetTrace(ctx context.Context, requestID string) (TraceRow, error) {
	var row TraceRow
	var raw []byte
	err := s.pool.QueryRow(ctx, `
		SELECT request_id, user_id, token_id, status, error_code, provider, upstream_model, stages, created_at
		FROM request_traces WHERE request_id=$1 AND created_at >= now() - interval '30 days'
	`, requestID).Scan(&row.RequestID, &row.UserID, &row.TokenID, &row.Status, &row.ErrorCode, &row.Provider, &row.UpstreamModel, &raw, &row.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return TraceRow{}, ErrNotFound
	}
	if err != nil {
		return TraceRow{}, err
	}
	if len(raw) > 0 && raw[0] == '[' {
		if err := json.Unmarshal(raw, &row.Stages); err != nil {
			return TraceRow{}, err
		}
		return row, nil
	}
	var doc struct {
		Stages        []usage.Stage       `json:"stages"`
		Attempts      []usage.Attempt     `json:"attempts"`
		Latency       usage.LatencySplit  `json:"latency"`
		Stream        *usage.StreamRhythm `json:"stream"`
		UpstreamError string              `json:"upstream_error"`
		Conversion    *usage.Conversion   `json:"conversion"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		return TraceRow{}, err
	}
	row.Stages = doc.Stages
	row.Attempts = doc.Attempts
	row.Latency = doc.Latency
	row.Stream = doc.Stream
	row.UpstreamError = doc.UpstreamError
	row.Conversion = doc.Conversion
	return row, nil
}
