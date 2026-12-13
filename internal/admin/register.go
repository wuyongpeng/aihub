package admin

import (
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"unicode/utf8"

	"aihub/internal/store"

	"golang.org/x/crypto/bcrypt"
)

var usernamePattern = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_-]{2,31}$`)

func (a *API) register(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid json")
		return
	}
	if !usernamePattern.MatchString(req.Username) || req.Username == "admin" {
		writeErr(w, http.StatusBadRequest, "用户名需要 3 到 32 位，以字母开头，只能包含字母、数字、下划线和短横线")
		return
	}
	n := utf8.RuneCountInString(req.Password)
	if n < 8 || n > 72 {
		writeErr(w, http.StatusBadRequest, "密码需要 8 到 72 位")
		return
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(req.Password), bcrypt.DefaultCost)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "internal error")
		return
	}
	id, err := a.store.RegisterUser(r.Context(), req.Username, string(hash))
	if errors.Is(err, store.ErrConflict) {
		writeErr(w, http.StatusConflict, "用户名已存在")
		return
	}
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	setCookie(w, a.secret, id, req.Username, "user")
	a.auditUser(r, req.Username, "register", "admin", req.Username, "ok", nil, map[string]string{"username": req.Username, "role": "user"}, nil)
	writeData(w, http.StatusCreated, map[string]any{"username": req.Username, "role": "user"})
}
