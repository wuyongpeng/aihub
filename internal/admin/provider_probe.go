package admin

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"time"
)

// upstreamTestResult 是连通性测试的结果，不含密钥。
type upstreamTestResult struct {
	OK             bool     `json:"ok"`
	Reachable      bool     `json:"reachable"`
	BaseURL        string   `json:"base_url"`
	PathPrefix     string   `json:"path_prefix"`
	ProtocolFamily string   `json:"protocol_family"`
	StatusCode     int      `json:"status_code"`
	LatencyMs      int64    `json:"latency_ms"`
	ModelCount     int      `json:"model_count"`
	Models         []string `json:"models"`
	Message        string   `json:"message"`
}

// probeUpstream 用密钥请求模型列表接口。prefix 为空时依次尝试常见前缀，
// family 为空时两种协议都试。拿到 2xx 就返回；否则优先报告鉴权失败，其次是接口不存在。
func probeUpstream(ctx context.Context, base, prefix, key, family string) upstreamTestResult {
	started := time.Now()
	prefixes := []string{prefix}
	if prefix == "" {
		prefixes = upstreamPrefixes
	}
	families := []string{family}
	if family == "" {
		families = []string{"openai", "anthropic"}
	}
	if family == "" {
		family = "openai"
	}
	result := upstreamTestResult{
		BaseURL: base, PathPrefix: NormalizePathPrefix(prefix), ProtocolFamily: family,
		Models: []string{}, Message: "上游没有返回可用的模型列表",
	}
	var authFailed, missing *upstreamTestResult
	for _, candidate := range prefixes {
		for _, f := range families {
			status, body, err := fetchModels(ctx, f, base, candidate, key)
			if err != nil {
				if result.StatusCode == 0 {
					result.Message = "连不上上游：" + err.Error()
				}
				continue
			}
			result.LatencyMs = time.Since(started).Milliseconds()
			switch {
			case status >= 200 && status < 300:
				result.OK = true
				result.Reachable = true
				result.StatusCode = status
				result.PathPrefix = candidate
				result.ProtocolFamily = f
				var payload struct {
					Data []struct {
						ID string `json:"id"`
					} `json:"data"`
				}
				_ = json.Unmarshal(body, &payload)
				for _, row := range payload.Data {
					if row.ID != "" {
						result.Models = append(result.Models, row.ID)
					}
				}
				result.ModelCount = len(result.Models)
				if len(result.Models) > 20 {
					result.Models = result.Models[:20]
				}
				result.Message = fmt.Sprintf("连接成功，读取到 %d 个模型", result.ModelCount)
				return result
			case status == http.StatusUnauthorized || status == http.StatusForbidden:
				r := result
				r.Reachable, r.StatusCode, r.PathPrefix, r.ProtocolFamily = true, status, candidate, family
				r.Message = fmt.Sprintf("地址可达，但密钥无效或没有权限（HTTP %d）。请检查 API Key。", status)
				authFailed = &r
			case status == http.StatusNotFound || status == http.StatusMethodNotAllowed:
				r := result
				r.Reachable, r.StatusCode, r.PathPrefix, r.ProtocolFamily = true, status, candidate, family
				r.Message = fmt.Sprintf("地址可达，但没有模型列表接口（HTTP %d）。可以保存后在模型页手动添加上游模型名。", status)
				missing = &r
			default:
				result.Reachable = true
				result.StatusCode = status
				result.PathPrefix, result.ProtocolFamily = candidate, f
				result.Message = fmt.Sprintf("上游返回 HTTP %d：%s", status, snippet(body))
			}
		}
	}
	if authFailed != nil {
		return *authFailed
	}
	if missing != nil {
		return *missing
	}
	return result
}

// testUpstream 在保存前测试表单里填写的地址、前缀和密钥。
func (a *API) testUpstream(w http.ResponseWriter, r *http.Request) {
	var req struct {
		BaseURL        string `json:"base_url"`
		PathPrefix     string `json:"path_prefix"`
		UpstreamKey    string `json:"upstream_key"`
		ProtocolFamily string `json:"protocol_family"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.BaseURL == "" || req.UpstreamKey == "" {
		writeErr(w, http.StatusBadRequest, "base_url and upstream_key are required")
		return
	}
	if req.ProtocolFamily != "" && req.ProtocolFamily != "openai" && req.ProtocolFamily != "anthropic" {
		writeErr(w, http.StatusBadRequest, "protocol_family must be openai or anthropic")
		return
	}
	base, prefix := SplitProviderURL(req.BaseURL, req.PathPrefix)
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	writeData(w, http.StatusOK, probeUpstream(ctx, base, prefix, req.UpstreamKey, req.ProtocolFamily))
}

// testSavedUpstream 用已保存的密钥测试供应商，用于列表里的“测试”按钮。
func (a *API) testSavedUpstream(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	_, family, prefix, base, key, _, err := a.store.ProviderUpstream(r.Context(), id)
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	if key == "" {
		writeErr(w, http.StatusBadRequest, "provider has no api key")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	writeData(w, http.StatusOK, probeUpstream(ctx, base, prefix, key, family))
}
