package store

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

func (s *PG) attachAccountStats(ctx context.Context, items []Account) error {
	if len(items) == 0 {
		return nil
	}
	ids := make([]int64, len(items))
	for i := range items {
		ids[i] = items[i].ID
	}
	rows, err := s.pool.Query(ctx, `
		SELECT a.id,
		       (SELECT COUNT(*) FROM tokens t WHERE t.user_id = a.id),
		       (SELECT COUNT(*) FROM end_users e WHERE e.user_id = a.id),
		       (SELECT COUNT(*) FROM usage_records u WHERE u.user_id = a.id),
		       (SELECT COALESCE(SUM(total_tokens), 0) FROM usage_records u WHERE u.user_id = a.id),
		       (SELECT COALESCE(SUM(cost), 0) FROM usage_records u WHERE u.user_id = a.id)
		FROM admin_users a
		WHERE a.id = ANY($1)
	`, ids)
	if err != nil {
		return err
	}
	defer rows.Close()
	type stat struct {
		tokens, users, requests, total int64
		cost                           float64
	}
	got := map[int64]stat{}
	for rows.Next() {
		var id int64
		var st stat
		if err := rows.Scan(&id, &st.tokens, &st.users, &st.requests, &st.total, &st.cost); err != nil {
			return err
		}
		got[id] = st
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for i := range items {
		st := got[items[i].ID]
		items[i].TokenCount = st.tokens
		items[i].EndUserCount = st.users
		items[i].Requests = st.requests
		items[i].TotalTokens = st.total
		items[i].Cost = st.cost
	}
	return nil
}

const tokenCols = `t.id, t.user_id, COALESCE(a.username,''), t.key_prefix, t.name, t.status, t.created_at, t.revoked_at, t.expires_at, t.model_scope_mode, t.allowed_models, t.last_used_at, t.capture_payload`

func scanToken(row pgx.Row) (Token, error) {
	var k Token
	err := row.Scan(&k.ID, &k.UserID, &k.Username, &k.Prefix, &k.Name, &k.Status, &k.CreatedAt, &k.RevokedAt, &k.ExpiresAt, &k.ModelScopeMode, &k.AllowedModels, &k.LastUsedAt, &k.CapturePayload)
	if k.AllowedModels == nil {
		k.AllowedModels = []string{}
	}
	if k.ModelScopeMode == "" {
		k.ModelScopeMode = "all"
	}
	return k, err
}

func (s *PG) ListTokensFiltered(ctx context.Context, userID *int64, status string) ([]Token, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT `+tokenCols+`
		FROM tokens t JOIN admin_users a ON a.id = t.user_id
		WHERE ($1::bigint IS NULL OR t.user_id = $1)
		  AND ($2 = '' OR t.status = $2)
		ORDER BY t.id DESC
	`, userID, status)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Token
	for rows.Next() {
		k, err := scanToken(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, k)
	}
	if out == nil {
		out = []Token{}
	}
	return out, rows.Err()
}

func (s *PG) GetToken(ctx context.Context, id int64) (Token, error) {
	k, err := scanToken(s.pool.QueryRow(ctx, `SELECT `+tokenCols+` FROM tokens t JOIN admin_users a ON a.id = t.user_id WHERE t.id=$1`, id))
	if err == pgx.ErrNoRows {
		return Token{}, ErrNotFound
	}
	return k, err
}

func (s *PG) InsertTokenFull(ctx context.Context, userID int64, name, prefix, hash, mode string, allowed []string, expires *time.Time) (Token, error) {
	if mode == "" {
		mode = "all"
	}
	if allowed == nil {
		allowed = []string{}
	}
	var id int64
	err := s.pool.QueryRow(ctx, `
		INSERT INTO tokens (user_id, key_hash, key_prefix, name, model_scope_mode, allowed_models, expires_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7)
		RETURNING id
	`, userID, hash, prefix, name, mode, allowed, expires).Scan(&id)
	if err != nil {
		return Token{}, err
	}
	return s.GetToken(ctx, id)
}

type TokenPatch struct {
	CapturePayload *bool
	Name           string
	ExpiresAt      *time.Time
	ClearExpires   bool
	ModelScopeMode string
	AllowedModels  []string
}

func (s *PG) UpdateToken(ctx context.Context, id int64, patch TokenPatch) (Token, error) {
	if patch.ModelScopeMode == "" {
		patch.ModelScopeMode = "all"
	}
	if patch.AllowedModels == nil {
		patch.AllowedModels = []string{}
	}
	tag, err := s.pool.Exec(ctx, `
		UPDATE tokens
		SET name=$2,
		    expires_at=CASE WHEN $3 THEN NULL ELSE COALESCE($4, expires_at) END,
		    model_scope_mode=$5,
		    allowed_models=$6,
		    capture_payload=COALESCE($7, capture_payload)
		WHERE id=$1
	`, id, patch.Name, patch.ClearExpires, patch.ExpiresAt, patch.ModelScopeMode, patch.AllowedModels, patch.CapturePayload)
	if err != nil {
		return Token{}, err
	}
	if tag.RowsAffected() == 0 {
		return Token{}, ErrNotFound
	}
	return s.GetToken(ctx, id)
}

func (s *PG) DisableToken(ctx context.Context, id int64) error {
	tag, err := s.pool.Exec(ctx, `UPDATE tokens SET status='disabled' WHERE id=$1 AND status='active'`, id)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *PG) DeleteToken(ctx context.Context, id int64) error {
	tag, err := s.pool.Exec(ctx, `DELETE FROM tokens WHERE id=$1`, id)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

type AuditLog struct {
	ID            int64           `json:"id"`
	AdminUsername string          `json:"admin_username"`
	Action        string          `json:"action"`
	ObjectType    string          `json:"object_type"`
	ObjectID      string          `json:"object_id"`
	CreatedAt     time.Time       `json:"created_at"`
	BeforeSummary json.RawMessage `json:"before_summary"`
	AfterSummary  json.RawMessage `json:"after_summary"`
	Result        string          `json:"result"`
	ErrorMessage  string          `json:"error_message,omitempty"`
}

func (s *PG) InsertAudit(ctx context.Context, row AuditLog) error {
	_, err := s.pool.Exec(ctx, `
		INSERT INTO audit_logs (admin_username, action, object_type, object_id, before_summary, after_summary, result, error_message)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8)
	`, row.AdminUsername, row.Action, row.ObjectType, row.ObjectID, nullRaw(row.BeforeSummary), nullRaw(row.AfterSummary), row.Result, nullStr(row.ErrorMessage))
	return err
}

func (s *PG) ListAudit(ctx context.Context, limit, offset int) ([]AuditLog, int64, error) {
	var total int64
	if err := s.pool.QueryRow(ctx, `SELECT COUNT(*) FROM audit_logs`).Scan(&total); err != nil {
		return nil, 0, err
	}
	rows, err := s.pool.Query(ctx, `
		SELECT id, admin_username, action, object_type, object_id, created_at, before_summary, after_summary, result, COALESCE(error_message,'')
		FROM audit_logs
		ORDER BY created_at DESC, id DESC
		LIMIT $1 OFFSET $2
	`, limit, offset)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	var out []AuditLog
	for rows.Next() {
		var row AuditLog
		if err := rows.Scan(&row.ID, &row.AdminUsername, &row.Action, &row.ObjectType, &row.ObjectID, &row.CreatedAt, &row.BeforeSummary, &row.AfterSummary, &row.Result, &row.ErrorMessage); err != nil {
			return nil, 0, err
		}
		out = append(out, row)
	}
	if out == nil {
		out = []AuditLog{}
	}
	return out, total, rows.Err()
}

type ModelEndpoint struct {
	ModelAlias    string   `json:"model_alias"`
	Protocols     []string `json:"client_protocols"`
	UpstreamModel string   `json:"upstream_model"`
	ProviderName  string   `json:"provider_name"`
	Priority      int      `json:"priority"`
	Status        string   `json:"status"`
	ModelID       int64    `json:"model_id"`
}

func (s *PG) ListModelEndpoints(ctx context.Context, modelID *int64, limit, offset int) ([]ModelEndpoint, int64, error) {
	if limit <= 0 || limit > 100 {
		limit = 20
	}
	if offset < 0 {
		offset = 0
	}
	where := "TRUE"
	args := []any{}
	if modelID != nil {
		args = append(args, *modelID)
		where = fmt.Sprintf("m.id = $%d", len(args))
	}
	var total int64
	if err := s.pool.QueryRow(ctx, `
		SELECT COUNT(*)
		FROM model_routes r
		JOIN models m ON m.id = r.model_id
		WHERE `+where, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	qargs := append(append([]any{}, args...), limit, offset)
	rows, err := s.pool.Query(ctx, fmt.Sprintf(`
		SELECT m.id, m.alias, m.client_protocols, r.upstream_model, p.name, r.priority, r.status
		FROM model_routes r
		JOIN models m ON m.id = r.model_id
		JOIN providers p ON p.id = r.provider_id
		WHERE %s
		ORDER BY m.alias, r.priority, r.id
		LIMIT $%d OFFSET $%d
	`, where, len(args)+1, len(args)+2), qargs...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	var out []ModelEndpoint
	for rows.Next() {
		var e ModelEndpoint
		if err := rows.Scan(&e.ModelID, &e.ModelAlias, &e.Protocols, &e.UpstreamModel, &e.ProviderName, &e.Priority, &e.Status); err != nil {
			return nil, 0, err
		}
		out = append(out, e)
	}
	if out == nil {
		out = []ModelEndpoint{}
	}
	return out, total, rows.Err()
}

func (s *PG) finishOverview(ctx context.Context, out Overview, from, to time.Time, label string, userID *int64) (Overview, error) {
	out.Trend = []TrendPoint{}
	unit := "day"
	if label == "today" {
		unit = "hour"
	}
	rows, err := s.pool.Query(ctx, `
		SELECT date_trunc($3, created_at), COUNT(*), COALESCE(SUM(total_tokens),0)::bigint,
		       COUNT(*) FILTER (WHERE status = 'error')
		FROM usage_records
		WHERE created_at >= $1 AND created_at < $2
		  AND ($4::bigint IS NULL OR user_id = $4)
		GROUP BY 1
		ORDER BY 1
	`, from, to, unit, userID)
	if err != nil {
		return Overview{}, err
	}
	defer rows.Close()
	for rows.Next() {
		var p TrendPoint
		if err := rows.Scan(&p.Bucket, &p.Requests, &p.Tokens, &p.Errors); err != nil {
			return Overview{}, err
		}
		out.Trend = append(out.Trend, p)
	}
	if err := rows.Err(); err != nil {
		return Overview{}, err
	}
	if out.Trend == nil {
		out.Trend = []TrendPoint{}
	}
	_ = s.pool.QueryRow(ctx, `
		SELECT
		  (SELECT COUNT(DISTINCT user_id) FROM usage_records WHERE created_at >= $1 AND created_at < $2 AND user_id IS NOT NULL AND ($3::bigint IS NULL OR user_id = $3)),
		  (SELECT COUNT(*) FROM models WHERE status = 'active'),
		  (SELECT COUNT(*) FROM providers WHERE status = 'active')
	`, from, to, userID).Scan(&out.ActiveUsers, &out.AvailableModels, &out.AvailableProviders)
	recent, _, err := s.ListUsage(ctx, UsageFilter{UserID: userID, From: &from, To: &to, Limit: 8})
	if err != nil {
		return Overview{}, err
	}
	out.Recent = recent
	errs, _, err := s.ListUsage(ctx, UsageFilter{UserID: userID, From: &from, To: &to, Status: "error", Limit: 8})
	if err != nil {
		return Overview{}, err
	}
	out.RecentErrors = errs
	return out, nil
}

func PeriodsOverlap(aStart time.Time, aEnd *time.Time, bStart time.Time, bEnd *time.Time) bool {
	aUntil := time.Date(9999, 1, 1, 0, 0, 0, 0, time.UTC)
	bUntil := aUntil
	if aEnd != nil {
		aUntil = *aEnd
	}
	if bEnd != nil {
		bUntil = *bEnd
	}
	return aStart.Before(bUntil) && bStart.Before(aUntil)
}
