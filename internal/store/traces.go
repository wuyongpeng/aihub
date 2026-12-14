package store

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"aihub/internal/redact"
	"aihub/internal/usage"

	"github.com/jackc/pgx/v5"
)

// payloadRetentionDays 是正文的保留天数，用量记录作为账单依据不受影响。
var payloadRetentionDays = 7

func SetPayloadRetentionDays(days int) {
	if days > 0 {
		payloadRetentionDays = days
	}
}

// PayloadRow 是解密后的请求和响应正文。
type PayloadRow struct {
	Request           string
	Response          string
	RequestTruncated  bool
	ResponseTruncated bool
}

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
		if row.Payload != nil {
			if err := s.insertPayload(ctx, row); err != nil {
				return err
			}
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

// insertPayload 在写入队列里处理正文：流式响应拼回文本、脱敏、用主密钥加密后落库。
// 这些都不在请求路径上执行。
func (s *PG) insertPayload(ctx context.Context, row usage.Record) error {
	if s.box == nil {
		return nil
	}
	req := redact.Text(string(row.Payload.Request))
	resp := redact.Text(usage.ResponseText(row.Payload.ResponseContentType, row.Payload.Response))
	reqEnc, err := s.box.Seal(req)
	if err != nil {
		return err
	}
	respEnc, err := s.box.Seal(resp)
	if err != nil {
		return err
	}
	_, err = s.pool.Exec(ctx, `
		INSERT INTO request_payloads (request_id, user_id, request_enc, response_enc, request_truncated, response_truncated)
		VALUES ($1,$2,$3,$4,$5,$6)
		ON CONFLICT (request_id) DO UPDATE SET
			request_enc=EXCLUDED.request_enc, response_enc=EXCLUDED.response_enc,
			request_truncated=EXCLUDED.request_truncated, response_truncated=EXCLUDED.response_truncated
	`, row.RequestID, row.UserID, reqEnc, respEnc, row.Payload.RequestTruncated, row.Payload.ResponseTruncated)
	return err
}

func (s *PG) GetPayload(ctx context.Context, requestID string) (PayloadRow, error) {
	var row PayloadRow
	var reqEnc, respEnc []byte
	err := s.pool.QueryRow(ctx, `
		SELECT request_enc, response_enc, request_truncated, response_truncated FROM request_payloads WHERE request_id=$1
	`, requestID).Scan(&reqEnc, &respEnc, &row.RequestTruncated, &row.ResponseTruncated)
	if errors.Is(err, pgx.ErrNoRows) {
		return PayloadRow{}, ErrNotFound
	}
	if err != nil {
		return PayloadRow{}, err
	}
	if s.box != nil {
		if len(reqEnc) > 0 {
			if plain, err := s.box.Open(reqEnc); err == nil {
				row.Request = plain
			}
		}
		if len(respEnc) > 0 {
			if plain, err := s.box.Open(respEnc); err == nil {
				row.Response = plain
			}
		}
	}
	return row, nil
}

// CleanupPayloads 删除超过保留天数的正文。
func (s *PG) CleanupPayloads(ctx context.Context) error {
	_, err := s.pool.Exec(ctx, `DELETE FROM request_payloads WHERE created_at < now() - make_interval(days => $1)`, payloadRetentionDays)
	return err
}
