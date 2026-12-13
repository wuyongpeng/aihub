package admin

import (
	"net/http"
	"testing"
)

func TestRoleAllows(t *testing.T) {
	if !roleAllows("admin", http.MethodPut, "/admin/api/accounts/1") {
		t.Fatal("admin")
	}
	if roleAllows("user", http.MethodGet, "/admin/api/providers") {
		t.Fatal("user providers")
	}
	if roleAllows("user", http.MethodGet, "/admin/api/accounts") {
		t.Fatal("user accounts")
	}
	if !roleAllows("user", http.MethodGet, "/admin/api/overview") {
		t.Fatal("overview")
	}
	if !roleAllows("user", http.MethodGet, "/admin/api/tokens") {
		t.Fatal("tokens")
	}
	if !roleAllows("user", http.MethodPost, "/admin/api/tokens") {
		t.Fatal("create token")
	}
	if !roleAllows("user", http.MethodGet, "/admin/api/usage-records/3") {
		t.Fatal("usage")
	}
	if !roleAllows("user", http.MethodPost, "/admin/api/playground") {
		t.Fatal("playground")
	}
	if !roleAllows("user", http.MethodGet, "/admin/api/catalog/models") {
		t.Fatal("catalog")
	}
	if !roleAllows("user", http.MethodGet, "/admin/api/gateway-endpoint") {
		t.Fatal("endpoint")
	}
	if !roleAllows("user", http.MethodGet, "/admin/api/rate-limits") {
		t.Fatal("rate limits")
	}
	if !roleAllows("user", http.MethodGet, "/admin/api/traces/abc") {
		t.Fatal("trace")
	}
	if roleAllows("user", http.MethodGet, "/admin/api/provider-health") {
		t.Fatal("provider health page is not a user endpoint")
	}
	if !roleAllows("user", http.MethodGet, "/admin/api/cost-trend") {
		t.Fatal("cost trend")
	}
	if !roleAllows("user", http.MethodGet, "/admin/api/end-users") || !roleAllows("user", http.MethodGet, "/admin/api/sessions/1/records") {
		t.Fatal("sessions")
	}
	if !roleAllows("user", http.MethodGet, "/admin/api/routing-policies") {
		t.Fatal("routing list")
	}
	if !roleAllows("user", http.MethodPut, "/admin/api/routing-policies/self") {
		t.Fatal("routing self")
	}
	if roleAllows("user", http.MethodPut, "/admin/api/routing-policies/global") {
		t.Fatal("user global")
	}
	if roleAllows("user", http.MethodPut, "/admin/api/routing-policies/users/1") {
		t.Fatal("user account routing")
	}
}
