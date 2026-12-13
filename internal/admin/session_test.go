package admin

import (
	"testing"
	"time"
)

func TestSessionRoundTrip(t *testing.T) {
	exp := time.Now().Add(time.Hour)
	tok := sign("secret", 7, "admin", exp)
	id, name, err := verify("secret", tok, time.Now())
	if err != nil || id != 7 || name != "admin" {
		t.Fatal(err, id, name)
	}
	if _, _, err := verify("other", tok, time.Now()); err == nil {
		t.Fatal("accepted bad secret")
	}
	old := sign("secret", 7, "admin", time.Now().Add(-time.Minute))
	if _, _, err := verify("secret", old, time.Now()); err == nil {
		t.Fatal("accepted expired")
	}
}
