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

// TraceDoc 随用量记录一起异步落库。
type TraceDoc struct {
	RequestID     string
	UserID        *int64
	TokenID       *int64
	Status        string
	ErrorCode     string
	Provider      string
	UpstreamModel string
	Stages        []Stage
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
