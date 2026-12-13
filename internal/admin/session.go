package admin

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"
)

const cookieName = "aigw_session"

func sign(secret string, userID int64, username, role string, exp time.Time) string {
	if role == "" {
		role = "admin"
	}
	payload := strconv.FormatInt(userID, 10) + "|" + username + "|" + role + "|" + strconv.FormatInt(exp.Unix(), 10)
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(payload))
	return base64.RawURLEncoding.EncodeToString([]byte(payload)) + "." + hex.EncodeToString(mac.Sum(nil))
}

func verify(secret, token string, now time.Time) (int64, string, string, error) {
	parts := strings.Split(token, ".")
	if len(parts) != 2 {
		return 0, "", "", errors.New("bad cookie")
	}
	raw, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return 0, "", "", err
	}
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(raw)
	if !hmac.Equal([]byte(hex.EncodeToString(mac.Sum(nil))), []byte(parts[1])) {
		return 0, "", "", errors.New("bad signature")
	}
	fields := strings.Split(string(raw), "|")
	var role string
	var expField string
	switch len(fields) {
	case 4:
		role = fields[2]
		expField = fields[3]
	case 3:
		role = "admin"
		expField = fields[2]
	default:
		return 0, "", "", errors.New("bad payload")
	}
	if role != "admin" && role != "user" {
		return 0, "", "", errors.New("bad role")
	}
	id, err := strconv.ParseInt(fields[0], 10, 64)
	if err != nil {
		return 0, "", "", err
	}
	exp, err := strconv.ParseInt(expField, 10, 64)
	if err != nil {
		return 0, "", "", err
	}
	if now.Unix() > exp {
		return 0, "", "", errors.New("expired")
	}
	return id, fields[1], role, nil
}

func setCookie(w http.ResponseWriter, secret string, userID int64, username, role string) {
	exp := time.Now().Add(24 * time.Hour)
	http.SetCookie(w, &http.Cookie{
		Name:     cookieName,
		Value:    sign(secret, userID, username, role, exp),
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Expires:  exp,
	})
}

func clearCookie(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{
		Name:     cookieName,
		Value:    "",
		Path:     "/",
		HttpOnly: true,
		MaxAge:   -1,
	})
}
