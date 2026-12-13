package usage

import "encoding/json"

// ParsedUsage 只保留上游真正返回的字段。缺省键保持 nil，不写成 0。
type ParsedUsage struct {
	CachedInput *int64
	CacheWrite  *int64
	Reasoning   *int64
	Raw         []byte
}

type tokenDetails struct {
	CachedTokens    *int64 `json:"cached_tokens"`
	ReasoningTokens *int64 `json:"reasoning_tokens"`
}

type usageObject struct {
	PromptTokensDetails      *tokenDetails `json:"prompt_tokens_details"`
	CompletionTokensDetails  *tokenDetails `json:"completion_tokens_details"`
	InputTokensDetails       *tokenDetails `json:"input_tokens_details"`
	OutputTokensDetails      *tokenDetails `json:"output_tokens_details"`
	CacheReadInputTokens     *int64        `json:"cache_read_input_tokens"`
	CacheCreationInputTokens *int64        `json:"cache_creation_input_tokens"`
}

// ParseUsage 从一段 usage JSON 取出缓存和推理 token。
func ParseUsage(raw []byte) ParsedUsage {
	var out ParsedUsage
	if len(raw) == 0 || string(raw) == "null" {
		return out
	}
	out.Raw = append([]byte(nil), raw...)
	var u usageObject
	if json.Unmarshal(raw, &u) != nil {
		return out
	}
	if u.PromptTokensDetails != nil {
		out.CachedInput = u.PromptTokensDetails.CachedTokens
	}
	if u.InputTokensDetails != nil && u.InputTokensDetails.CachedTokens != nil {
		out.CachedInput = u.InputTokensDetails.CachedTokens
	}
	if u.CacheReadInputTokens != nil {
		out.CachedInput = u.CacheReadInputTokens
	}
	out.CacheWrite = u.CacheCreationInputTokens
	if u.CompletionTokensDetails != nil {
		out.Reasoning = u.CompletionTokensDetails.ReasoningTokens
	}
	if u.OutputTokensDetails != nil && u.OutputTokensDetails.ReasoningTokens != nil {
		out.Reasoning = u.OutputTokensDetails.ReasoningTokens
	}
	return out
}

// MergeRaw 把后出现的 usage 对象合并进先出现的对象，保留两边都有的键。
func MergeRaw(dst, src []byte) []byte {
	if len(src) == 0 || string(src) == "null" {
		return dst
	}
	if len(dst) == 0 || string(dst) == "null" {
		return append([]byte(nil), src...)
	}
	var a, b map[string]any
	if json.Unmarshal(dst, &a) != nil || json.Unmarshal(src, &b) != nil {
		return append([]byte(nil), src...)
	}
	for k, v := range b {
		a[k] = v
	}
	merged, err := json.Marshal(a)
	if err != nil {
		return append([]byte(nil), src...)
	}
	return merged
}

// ObjectUsage 从整段 JSON 里取出顶层 usage 对象。
func ObjectUsage(body []byte) []byte {
	var envelope struct {
		Usage json.RawMessage `json:"usage"`
	}
	if json.Unmarshal(body, &envelope) != nil {
		return nil
	}
	if len(envelope.Usage) == 0 || string(envelope.Usage) == "null" {
		return nil
	}
	return append([]byte(nil), envelope.Usage...)
}
