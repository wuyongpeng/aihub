package admin

import (
	"testing"
	"time"
)

func TestSessionRoundTrip(t *testing.T) {
	exp := time.Now().Add(time.Hour)
	tok := sign("secret", 7, "admin", "admin", exp)
	id, name, role, err := verify("secret", tok, time.Now())
	if err != nil || id != 7 || name != "admin" || role != "admin" {
		t.Fatal(err, id, name, role)
	}
	if _, _, _, err := verify("other", tok, time.Now()); err == nil {
		t.Fatal("accepted bad secret")
	}
	old := sign("secret", 7, "admin", "admin", time.Now().Add(-time.Minute))
	if _, _, _, err := verify("secret", old, time.Now()); err == nil {
		t.Fatal("accepted expired")
	}
	userTok := sign("secret", 8, "user", "user", exp)
	_, _, role, err = verify("secret", userTok, time.Now())
	if err != nil || role != "user" {
		t.Fatal(err, role)
	}
}
