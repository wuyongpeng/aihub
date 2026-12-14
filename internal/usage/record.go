// Package usage 定义调用记录，以及进程内批量写入队列。
// 队列不经过 Redis。热路径只做一次 channel 发送。
package usage

import "time"

type Record struct {
	RequestID              string
	Protocol               string
	UserID                 *int64
	EndUserID              *int64
	SessionID              string
	ModelAlias             string
	PublicID               string
	RequestedModel         string
	Provider               string
	UpstreamModel          string
	UpstreamRequestID      string
	IsStream               bool
	Status                 string
	ErrorCode              string
	HTTPStatus             int
	ClientDisconnected     bool
	RetryCount             int
	FinishReason           string
	InputTokens            *int64
	OutputTokens           *int64
	TotalTokens            *int64
	GatewayTTFTMs          *int64
	UpstreamTTFTMs         *int64
	UpstreamFirstContent   *int64
	UpstreamReasoningFirst *int64
	TotalDurationMs        int64
	ChunkGapAvgMs          *int64
	ChunkGapMaxMs          *int64
	InputPrice             *float64
	OutputPrice            *float64
	Cost                   *float64
	CachedInputTokens      *int64
	CacheWriteTokens       *int64
	ReasoningTokens        *int64
	CachedInputCost        *float64
	CacheWriteCost         *float64
	ReasoningCost          *float64
	TokenID                *int64
	ModelID                *int64
	ProviderID             *int64
	PriceVersionID         *int64
	UsageRaw               []byte
	SortStrategy           string
	TenantID               string
	CreatedAt              time.Time
	Trace                  *TraceDoc
	Payload                *Payload
}

// Cost 按「人民币元 / 100 万 token」计算。任一端 token 未知时返回 nil，不把未知当成 0。
func Cost(inTok, outTok *int64, inPrice, outPrice float64) *float64 {
	if inTok == nil || outTok == nil {
		return nil
	}
	v := (float64(*inTok)*inPrice + float64(*outTok)*outPrice) / 1_000_000
	return &v
}

func MsPtr(d time.Duration, ok bool) *int64 {
	if !ok {
		return nil
	}
	v := d.Milliseconds()
	return &v
}

func I64(v int64) *int64 { return &v }

func Sum(in, out *int64, total *int64) *int64 {
	if total != nil {
		return total
	}
	if in == nil || out == nil {
		return nil
	}
	v := *in + *out
	return &v
}
