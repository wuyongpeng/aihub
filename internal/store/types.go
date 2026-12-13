package store

import (
	"errors"
	"time"
)

var ErrNotFound = errors.New("not found")
var ErrConflict = errors.New("conflict")

type Principal struct {
	ApplicationID int64
	Name          string
	TenantID      string
	KeyID         int64
}

type Limits struct {
	RPM         int
	TPM         int
	Concurrency int
}

type Price struct {
	Input  float64
	Output float64
}

type Route struct {
	ProviderID        int64
	ProviderName      string
	ProtocolFamily    string
	SupportsResponses bool
	BaseURL           string
	APIKey            string
	UpstreamModel     string
	Priority          int
	FirstByte         time.Duration
	Idle              time.Duration
	Total             time.Duration
}

type ResolvedModel struct {
	ID        int64
	Alias     string
	Protocols []string
	Routes    []Route
}

type PublicModel struct {
	ID      string
	OwnedBy string
}

type Application struct {
	ID          int64     `json:"id"`
	Name        string    `json:"name"`
	Description string    `json:"description"`
	Status      string    `json:"status"`
	RPMLimit    int       `json:"rpm_limit"`
	TPMLimit    int       `json:"tpm_limit"`
	Concurrency int       `json:"concurrency_limit"`
	TenantID    *string   `json:"tenant_id"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
}

type APIKey struct {
	ID            int64      `json:"id"`
	ApplicationID int64      `json:"application_id"`
	Prefix        string     `json:"prefix"`
	Name          string     `json:"name"`
	Status        string     `json:"status"`
	CreatedAt     time.Time  `json:"created_at"`
	RevokedAt     *time.Time `json:"revoked_at"`
	Plaintext     string     `json:"plaintext,omitempty"`
}

type Provider struct {
	ID                 int64  `json:"id"`
	Name               string `json:"name"`
	ProtocolFamily     string `json:"protocol_family"`
	SupportsResponses  bool   `json:"supports_responses"`
	BaseURL            string `json:"base_url"`
	APIKeyMasked       string `json:"api_key_masked"`
	TimeoutFirstByteMs int    `json:"timeout_first_byte_ms"`
	TimeoutIdleMs      int    `json:"timeout_idle_ms"`
	TimeoutTotalMs     int    `json:"timeout_total_ms"`
	Status             string `json:"status"`
}

type ProviderInput struct {
	Name               string
	ProtocolFamily     string
	SupportsResponses  bool
	BaseURL            string
	APIKey             string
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
	ID               int64        `json:"id"`
	Alias            string       `json:"alias"`
	ClientProtocols  []string     `json:"client_protocols"`
	Status           string       `json:"status"`
	Routes           []ModelRoute `json:"routes"`
	Prices           []ModelPrice `json:"prices,omitempty"`
}

type ModelPrice struct {
	ID          int64     `json:"id"`
	InputPrice  float64   `json:"input_price"`
	OutputPrice float64   `json:"output_price"`
	EffectiveAt time.Time `json:"effective_at"`
}

type ModelInput struct {
	Alias           string       `json:"alias"`
	ClientProtocols []string     `json:"client_protocols"`
	Status          string       `json:"status"`
	Routes          []ModelRoute `json:"routes"`
}

type EndUserRow struct {
	ID             int64     `json:"id"`
	ApplicationID  int64     `json:"application_id"`
	ExternalUserID string    `json:"external_user_id"`
	CreatedAt      time.Time `json:"created_at"`
	Requests       int64     `json:"requests"`
	InputTokens    int64     `json:"input_tokens"`
	OutputTokens   int64     `json:"output_tokens"`
	TotalTokens    int64     `json:"total_tokens"`
	Cost           float64   `json:"cost"`
}

type SessionRow struct {
	ID                int64     `json:"id"`
	ApplicationID     int64     `json:"application_id"`
	EndUserID         *int64    `json:"end_user_id"`
	ExternalSessionID string    `json:"external_session_id"`
	FirstSeenAt       time.Time `json:"first_seen_at"`
	LastSeenAt        time.Time `json:"last_seen_at"`
	Requests          int64     `json:"requests"`
	TotalTokens       int64     `json:"total_tokens"`
	Cost              float64   `json:"cost"`
}

type UsageRow struct {
	ID                   int64      `json:"id"`
	RequestID            string     `json:"request_id"`
	Protocol             string     `json:"protocol"`
	ApplicationID        *int64     `json:"application_id"`
	ApplicationName      string     `json:"application_name"`
	EndUserID            *int64     `json:"end_user_id"`
	ExternalUserID       string     `json:"external_user_id"`
	SessionID            *string    `json:"session_id"`
	ModelAlias           string     `json:"model_alias"`
	Provider             *string    `json:"provider"`
	UpstreamModel        *string    `json:"upstream_model"`
	UpstreamRequestID    *string    `json:"upstream_request_id"`
	IsStream             bool       `json:"is_stream"`
	Status               string     `json:"status"`
	ErrorCode            *string    `json:"error_code"`
	HTTPStatus           *int       `json:"http_status"`
	ClientDisconnected   bool       `json:"client_disconnected"`
	RetryCount           int        `json:"retry_count"`
	FinishReason         *string    `json:"finish_reason"`
	InputTokens          *int64     `json:"input_tokens"`
	OutputTokens         *int64     `json:"output_tokens"`
	TotalTokens          *int64     `json:"total_tokens"`
	GatewayTTFTMs        *int64     `json:"gateway_ttft_ms"`
	UpstreamTTFTMs       *int64     `json:"upstream_ttft_ms"`
	UpstreamFirstContent *int64     `json:"upstream_first_content_ms"`
	TotalDurationMs      *int64     `json:"total_duration_ms"`
	ChunkGapAvgMs        *int64     `json:"chunk_gap_avg_ms"`
	ChunkGapMaxMs        *int64     `json:"chunk_gap_max_ms"`
	InputPrice           *float64   `json:"input_price"`
	OutputPrice          *float64   `json:"output_price"`
	Cost                 *float64   `json:"cost"`
	TenantID             *string    `json:"tenant_id"`
	CreatedAt            time.Time  `json:"created_at"`
}

type UsageFilter struct {
	ApplicationID *int64
	EndUserID     *int64
	SessionID     string
	ModelAlias    string
	Protocol      string
	Status        string
	From          *time.Time
	To            *time.Time
	Limit         int
	Offset        int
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

type Overview struct {
	Range         string        `json:"range"`
	From          time.Time     `json:"from"`
	To            time.Time     `json:"to"`
	Summary       Summary       `json:"summary"`
	ByApplication []Bucket      `json:"by_application"`
	ByModel       []Bucket      `json:"by_model"`
	ByProtocol    []Bucket      `json:"by_protocol"`
	ByError       []ErrorBucket `json:"by_error"`
}
