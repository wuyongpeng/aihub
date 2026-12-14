package admin

import (
	"net/http"
	"strings"
)

// roleAllows 决定普通用户能调用哪些已有接口。
// 令牌、自己的用量、模型列表和自己的路由策略对普通用户开放。
// 用户管理、模型写入、供应商和审计对普通用户关闭。
func roleAllows(role, method, path string) bool {
	if role == "" || role == "admin" {
		return true
	}
	if role != "user" {
		return false
	}
	p := path
	if i := strings.Index(p, "/admin/api"); i >= 0 {
		p = p[i+len("/admin/api"):]
	}
	switch {
	case p == "/me" || p == "/overview":
		return method == http.MethodGet
	case p == "/usage-records" || strings.HasPrefix(p, "/usage-records/"):
		return method == http.MethodGet
	case p == "/tokens" || strings.HasPrefix(p, "/tokens/"):
		return true
	case p == "/catalog/models" || p == "/price-catalog" || p == "/latency-stats" || p == "/gateway-endpoint" || p == "/rate-limits" || strings.HasPrefix(p, "/traces/") || p == "/cost-trend":
		return method == http.MethodGet
	case p == "/end-users" || strings.HasPrefix(p, "/end-users/") || p == "/sessions" || strings.HasPrefix(p, "/sessions/"):
		return method == http.MethodGet
	case p == "/models":
		return method == http.MethodGet
	case p == "/playground" || p == "/playground/stream":
		return method == http.MethodPost
	case p == "/routing-policies":
		return method == http.MethodGet
	case p == "/routing-policies/self":
		return method == http.MethodPut
	default:
		return false
	}
}
