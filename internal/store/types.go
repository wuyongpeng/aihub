package store

import (
	"encoding/json"
	"errors"
	"time"
)

var ErrNotFound = errors.New("not found")
var ErrConflict = errors.New("conflict")
var ErrOverlap = errors.New("price periods overlap")

type Principal struct {
	UserID         int64
	Name           string
	TenantID       string
	TokenID        int64
	ExpiresAt      *time.Time
	ModelScopeMode string
	AllowedModels  []string
	CapturePayload bool
}

func (p *Principal) Expired(now time.Time) bool {
	return p.ExpiresAt != nil && !p.ExpiresAt.After(now)
}

// ModelAllowed 在认证之后判断。all 放行该账号可用的全部模型；allowlist 为空则全部拒绝。
func (p *Principal) ModelAllowed(model string) bool {
	mode := p.ModelScopeMode
	if mode == "" || mode == "all" {
		return true
	}
	if mode != "allowlist" {
		return false
	}
	for _, name := range p.AllowedModels {
		if name == model {
			return true
		}
	}
	return false
}

type Limits struct {
	RPM         int
	TPM         int
	TPD         int
	Concurrency int
	DailySpend  float64
	TotalSpend  float64
}

type Price struct {
	ID          int64
	Input       float64
	Output      float64
	CachedInput *float64
	CacheWrite  *float64
	Reasoning   *float64
}

type Route struct {
	ProviderID         int64
	ProviderName       string
	ProtocolFamily     string
	SupportsResponses  bool
	SupportedEndpoints []string
	BaseURL            string
	PathPrefix         string
	UpstreamKey        string
	UpstreamModel      string
	Priority           int
	ID                 int64
	UpstreamCost       *float64
	FirstByte          time.Duration
	Idle               time.Duration
	Total              time.Duration
	ModelID            int64
	PublicID           string
}

type ResolvedModel struct {
	ID        int64
	Alias     string
	PublicID  string
	Protocols []string
	Routes    []Route
}

type PublicModel struct {
	ID      string
	OwnedBy string
}

type Account struct {
	ID           int64     `json:"id"`
	Username     string    `json:"username"`
	Role         string    `json:"role"`
	Status       string    `json:"status"`
	RPMLimit     int       `json:"rpm_limit"`
	TPMLimit     int       `json:"tpm_limit"`
	TPDLimit     int       `json:"tpd_limit"`
	Concurrency  int       `json:"concurrency_limit"`
	DailySpend   float64   `json:"daily_spend_limit"`
	TotalSpend   float64   `json:"total_spend_limit"`
	Email        string    `json:"email,omitempty"`
	CreatedAt    time.Time `json:"created_at"`
	TokenCount   int64     `json:"token_count"`
	EndUserCount int64     `json:"end_user_count"`
	Requests     int64     `json:"requests"`
	TotalTokens  int64     `json:"total_tokens"`
	Cost         float64   `json:"cost"`
	SpentToday   float64   `json:"spent_today"`
	SpentTotal   float64   `json:"spent_total"`
}

type Token struct {
	ID             int64      `json:"id"`
	UserID         int64      `json:"user_id"`
	Username       string     `json:"username,omitempty"`
	Prefix         string     `json:"prefix"`
	Name           string     `json:"name"`
	Status         string     `json:"status"`
	CreatedAt      time.Time  `json:"created_at"`
	RevokedAt      *time.Time `json:"revoked_at"`
	ExpiresAt      *time.Time `json:"expires_at"`
	ModelScopeMode string     `json:"model_scope_mode"`
	AllowedModels  []string   `json:"allowed_models"`
	CapturePayload bool       `json:"capture_payload"`
	LastUsedAt     *time.Time `json:"last_used_at"`
	Plaintext      string     `json:"plaintext,omitempty"`
}

// DefaultPathPrefix 是供应商没有配置接口前缀时使用的前缀。
const DefaultPathPrefix = "/v1"

type Provider struct {
	ID                 int64    `json:"id"`
	Name               string   `json:"name"`
	Slug               string   `json:"slug"`
	ProtocolFamily     string   `json:"protocol_family"`
	SupportsResponses  bool     `json:"supports_responses"`
	BaseURL            string   `json:"base_url"`
	PathPrefix         string   `json:"path_prefix"`
	UpstreamKeyMasked  string   `json:"upstream_key_masked"`
	SupportedEndpoints []string `json:"supported_endpoints"`
	TimeoutFirstByteMs int      `json:"-"`
	TimeoutIdleMs      int      `json:"-"`
	TimeoutTotalMs     int      `json:"-"`
	TimeoutFirstByteS  int      `json:"timeout_first_byte_s"`
	TimeoutIdleS       int      `json:"timeout_idle_s"`
	TimeoutTotalS      int      `json:"timeout_total_s"`
	Status             string   `json:"status"`
	ModelCount         int64    `json:"model_count,omitempty"`
}

type ProviderInput struct {
	Name               string
	ProtocolFamily     string
	SupportsResponses  bool
	BaseURL            string
	PathPrefix         string
	UpstreamKey        string
	SupportedEndpoints []string
	TimeoutFirstByteMs int
	TimeoutIdleMs      int
	TimeoutTotalMs     int
	Status             string
}

type ModelRoute struct {
	ID            int64  `json:"id"`
	ProviderID    int64  `json:"provider_id"`
	ProviderName  string `json:"provider_name,omitempty"`
	UpstreamModel string `json:"upstream_model"`
	Priority      int    `json:"priority"`
	Status        string `json:"status"`
}

type Model struct {
	ID              int64        `json:"id"`
	Alias           string       `json:"alias"`
	PublicID        string       `json:"public_id"`
	ProviderID      *int64       `json:"provider_id"`
	ProviderSlug    string       `json:"provider_slug,omitempty"`
	UpstreamModel   string       `json:"upstream_model"`
	Vendor          string       `json:"vendor"`
	ModelName       string       `json:"model_name"`
	DisplayName     string       `json:"display_name"`
	ClientProtocols []string     `json:"client_protocols"`
	Status          string       `json:"status"`
	Routes          []ModelRoute `json:"routes"`
	Prices          []ModelPrice `json:"prices,omitempty"`
	ProviderCount   int          `json:"provider_count"`
	InputPrice      *float64     `json:"input_price"`
	OutputPrice     *float64     `json:"output_price"`
	InputCost       *float64     `json:"input_cost"`
	CachedInputCost *float64     `json:"cached_input_cost"`
	OutputCost      *float64     `json:"output_cost"`
	CostCurrency    string       `json:"cost_currency"`
	CostSource      string       `json:"cost_source"`
	CostUnit        string       `json:"cost_unit"`
	Unsplit         bool         `json:"unsplit"`
}

type ModelPrice struct {
	ID               int64      `json:"id"`
	InputPrice       float64    `json:"input_price"`
	OutputPrice      float64    `json:"output_price"`
	CachedInputPrice *float64   `json:"cached_input_price"`
	CacheWritePrice  *float64   `json:"cache_write_price"`
	ReasoningPrice   *float64   `json:"reasoning_price"`
	Currency         string     `json:"currency"`
	EffectiveAt      time.Time  `json:"effective_from"`
	EffectiveUntil   *time.Time `json:"effective_until"`
	CreatedBy        *string    `json:"created_by"`
}

type ModelInput struct {
	Alias           string       `json:"alias"`
	DisplayName     string       `json:"display_name"`
	ClientProtocols []string     `json:"client_protocols"`
	Status          string       `json:"status"`
	Routes          []ModelRoute `json:"routes"`
}

type EndUserRow struct {
	ID             int64      `json:"id"`
	UserID         int64      `json:"user_id"`
	Username       string     `json:"username"`
	ExternalUserID string     `json:"external_user_id"`
	CreatedAt      time.Time  `json:"created_at"`
	FirstSeenAt    *time.Time `json:"first_seen_at"`
	LastSeenAt     *time.Time `json:"last_seen_at"`
	SessionCount   int64      `json:"session_count"`
	Requests       int64      `json:"requests"`
	InputTokens    int64      `json:"input_tokens"`
	OutputTokens   int64      `json:"output_tokens"`
	TotalTokens    int64      `json:"total_tokens"`
	Cost           float64    `json:"cost"`
}

type SessionRow struct {
	ID                int64     `json:"id"`
	UserID            int64     `json:"user_id"`
	EndUserID         *int64    `json:"end_user_id"`
	ExternalSessionID string    `json:"external_session_id"`
	FirstSeenAt       time.Time `json:"first_seen_at"`
	LastSeenAt        time.Time `json:"last_seen_at"`
	Requests          int64     `json:"requests"`
	TotalTokens       int64     `json:"total_tokens"`
	Cost              float64   `json:"cost"`
	Username          string    `json:"username,omitempty"`
}

type UsageRow struct {
	ID                   int64           `json:"id"`
	RequestID            string          `json:"request_id"`
	Protocol             string          `json:"protocol"`
	UserID               *int64          `json:"user_id"`
	Username             string          `json:"username"`
	EndUserID            *int64          `json:"end_user_id"`
	ExternalUserID       string          `json:"external_user_id"`
	SessionID            *string         `json:"session_id"`
	ModelAlias           string          `json:"model_alias"`
	PublicID             string          `json:"public_id"`
	RequestedModel       string          `json:"requested_model"`
	Provider             *string         `json:"provider"`
	UpstreamModel        *string         `json:"upstream_model"`
	UpstreamRequestID    *string         `json:"upstream_request_id"`
	IsStream             bool            `json:"is_stream"`
	Status               string          `json:"status"`
	ErrorCode            *string         `json:"error_code"`
	HTTPStatus           *int            `json:"http_status"`
	ClientDisconnected   bool            `json:"client_disconnected"`
	RetryCount           int             `json:"retry_count"`
	FinishReason         *string         `json:"finish_reason"`
	InputTokens          *int64          `json:"input_tokens"`
	OutputTokens         *int64          `json:"output_tokens"`
	TotalTokens          *int64          `json:"total_tokens"`
	GatewayTTFTMs        *int64          `json:"gateway_ttft_ms"`
	UpstreamTTFTMs       *int64          `json:"upstream_ttft_ms"`
	UpstreamFirstContent *int64          `json:"upstream_first_content_ms"`
	TotalDurationMs      *int64          `json:"total_duration_ms"`
	ChunkGapAvgMs        *int64          `json:"chunk_gap_avg_ms"`
	ChunkGapMaxMs        *int64          `json:"chunk_gap_max_ms"`
	InputPrice           *float64        `json:"input_price"`
	OutputPrice          *float64        `json:"output_price"`
	Cost                 *float64        `json:"cost"`
	CachedInputTokens    *int64          `json:"cached_input_tokens"`
	CacheWriteTokens     *int64          `json:"cache_write_tokens"`
	ReasoningTokens      *int64          `json:"reasoning_tokens"`
	CachedInputCost      *float64        `json:"cached_input_cost"`
	CacheWriteCost       *float64        `json:"cache_write_cost"`
	ReasoningCost        *float64        `json:"reasoning_cost"`
	PriceVersionID       *int64          `json:"price_version_id"`
	TokenID              *int64          `json:"token_id"`
	ModelID              *int64          `json:"model_id"`
	ProviderID           *int64          `json:"provider_id"`
	UsageRaw             json.RawMessage `json:"usage_raw"`
	SortStrategy         *string         `json:"sort_strategy"`
	TenantID             *string         `json:"tenant_id"`
	CreatedAt            time.Time       `json:"created_at"`
}

type UsageFilter struct {
	UserID     *int64
	EndUserID  *int64
	SessionID  string
	ModelAlias string
	Protocol   string
	Status     string
	Provider   string
	From       *time.Time
	To         *time.Time
	Limit      int
	Offset     int
}

type Summary struct {
	Requests     int64   `json:"requests"`
	Success      int64   `json:"success"`
	SuccessRate  float64 `json:"success_rate"`
	InputTokens  int64   `json:"input_tokens"`
	OutputTokens int64   `json:"output_tokens"`
	TotalTokens  int64   `json:"total_tokens"`
	Cost         float64 `json:"cost"`
	AvgTTFTMs    float64 `json:"avg_ttft_ms"`
	P95TTFTMs    float64 `json:"p95_ttft_ms"`
}

type Bucket struct {
	Name        string  `json:"name"`
	Requests    int64   `json:"requests"`
	Tokens      int64   `json:"tokens"`
	Cost        float64 `json:"cost"`
	SuccessRate float64 `json:"success_rate"`
}

type ErrorBucket struct {
	Code  string `json:"code"`
	Count int64  `json:"count"`
}

type TrendPoint struct {
	Bucket   time.Time `json:"bucket"`
	Requests int64     `json:"requests"`
	Tokens   int64     `json:"tokens"`
	Errors   int64     `json:"errors"`
}

type Overview struct {
	Range              string        `json:"range"`
	From               time.Time     `json:"from"`
	To                 time.Time     `json:"to"`
	Summary            Summary       `json:"summary"`
	ByUser             []Bucket      `json:"by_user"`
	ByModel            []Bucket      `json:"by_model"`
	ByProtocol         []Bucket      `json:"by_protocol"`
	ByError            []ErrorBucket `json:"by_error"`
	Trend              []TrendPoint  `json:"trend"`
	ActiveUsers        int64         `json:"active_users"`
	AvailableModels    int64         `json:"available_models"`
	AvailableProviders int64         `json:"available_providers"`
	Recent             []UsageRow    `json:"recent"`
	RecentErrors       []UsageRow    `json:"recent_errors"`
}
