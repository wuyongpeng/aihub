package admin

import (
	"net/http"
	"strings"
)

// roleAllows 决定普通用户能调用哪些已有接口。
// 令牌页和请求日志会读取项目列表、模型列表，这两类 GET 保留。
// 项目写入、终端用户、模型写入、接入端点、供应商和审计对普通用户关闭。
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
	case p == "/projects":
		return method == http.MethodGet
	case strings.HasPrefix(p, "/projects/") && strings.HasSuffix(p, "/tokens"):
		return method == http.MethodGet || method == http.MethodPost
	case p == "/models":
		return method == http.MethodGet
	case p == "/routing-policies":
		return method == http.MethodGet
	case p == "/routing-policies/self":
		return method == http.MethodPut
	default:
		return false
	}
}
