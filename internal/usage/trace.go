package usage

import "time"

// Stage 是调用链上的一个节点。时间只记录起止，不保存请求或响应正文。
type Stage struct {
	ID         string    `json:"id"`
	Result     string    `json:"result"`
	ErrorCode  string    `json:"error_code,omitempty"`
	StartedAt  time.Time `json:"started_at"`
	EndedAt    time.Time `json:"ended_at"`
	DurationMs int64     `json:"duration_ms"`
}

// Attempt 是一次上游尝试。只保留供应商、模型和错误码，不保存正文。
type Attempt struct {
	Provider      string `json:"provider"`
	UpstreamModel string `json:"upstream_model"`
	ErrorCode     string `json:"error_code,omitempty"`
	ErrorMessage  string `json:"error_message,omitempty"`
	DurationMs    int64  `json:"duration_ms"`
	SwitchedTo    string `json:"switched_to,omitempty"`
	Result        string `json:"result"`
}

// LatencySplit 是网关开销、上游首包和流式输出的毫秒数。
type LatencySplit struct {
	GatewayMs  int64 `json:"gateway_ms"`
	UpstreamMs int64 `json:"upstream_ms"`
	StreamMs   int64 `json:"stream_ms"`
	// ReasoningMs 是从第一个思考 token 到第一个正文 token 的时间，模型没有流式输出思考过程时为 0。
	ReasoningMs int64 `json:"reasoning_ms"`
}

// StreamRhythm 保存首包时间和不超过 200 个包间隔采样，不保存分片内容。
type StreamRhythm struct {
	FirstByteMs int64   `json:"first_byte_ms"`
	GapAvgMs    int64   `json:"gap_avg_ms"`
	GapMaxMs    int64   `json:"gap_max_ms"`
	GapsMs      []int64 `json:"gaps_ms"`
}

// TraceDoc 随用量记录一起异步落库。
type TraceDoc struct {
	RequestID     string
	UserID        *int64
	TokenID       *int64
	Status        string
	ErrorCode     string
	Provider      string
	UpstreamModel string
	UpstreamError string
	Stages        []Stage
	Attempts      []Attempt
	Latency       LatencySplit
	Stream        *StreamRhythm
	Conversion    *Conversion
	CreatedAt     time.Time
}

var StageOrder = []string{"receive", "auth", "resolve", "limit", "route", "connect", "first_byte", "stream", "finish"}

// TraceBuilder 在内存里记录节点。未开始的节点在结束时标成未执行。
type TraceBuilder struct {
	started map[string]time.Time
	stages  map[string]Stage
	now     func() time.Time
}

func NewTraceBuilder() *TraceBuilder {
	return &TraceBuilder{started: map[string]time.Time{}, stages: map[string]Stage{}, now: time.Now}
}

func (b *TraceBuilder) Begin(id string) {
	if b == nil {
		return
	}
	if _, ok := b.started[id]; ok {
		return
	}
	b.started[id] = b.now()
}

func (b *TraceBuilder) End(id, result, code string) {
	if b == nil {
		return
	}
	// 阶段结束后不再改写。同一条路径可能在收尾时再次标记路由阶段，
	// 那样会把耗时覆盖成整段请求的时间。
	if _, done := b.stages[id]; done {
		return
	}
	start, ok := b.started[id]
	if !ok {
		start = b.now()
	}
	end := b.now()
	b.stages[id] = Stage{
		ID: id, Result: result, ErrorCode: code, StartedAt: start, EndedAt: end, DurationMs: end.Sub(start).Milliseconds(),
	}
}

func (b *TraceBuilder) Pass(id string) { b.End(id, "pass", "") }

func (b *TraceBuilder) Fail(id, code string) { b.End(id, "fail", code) }

func (b *TraceBuilder) Stages() []Stage {
	out := make([]Stage, 0, len(StageOrder))
	for _, id := range StageOrder {
		if st, ok := b.stages[id]; ok {
			out = append(out, st)
			continue
		}
		out = append(out, Stage{ID: id, Result: "skipped"})
	}
	return out
}
