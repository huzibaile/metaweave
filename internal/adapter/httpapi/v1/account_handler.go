package v1

import (
	"context"
	"errors"
	"net/http"

	appaccount "github.com/huzibaile/metaweave/internal/app/account"
	"github.com/huzibaile/metaweave/internal/platform/auth"
)

// AccountService 是本地账号口令登录的认证面（DEF-053）。
type AccountService interface {
	Login(ctx context.Context, username, password, userAgent string) (*appaccount.LoginResult, error)
	Logout(ctx context.Context, sessionID string) error
}

type loginRequest struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

func (h *Handler) login(w http.ResponseWriter, r *http.Request) {
	var req loginRequest
	if !decodeOrFail(w, r, &req) {
		return
	}
	result, err := h.accounts.Login(r.Context(), req.Username, req.Password, r.UserAgent())
	if err != nil {
		switch {
		case errors.Is(err, appaccount.ErrLocked):
			writeError(w, http.StatusTooManyRequests, "account_locked", "登录失败次数过多，账号已暂时锁定，请稍后再试")
		case errors.Is(err, appaccount.ErrDisabled):
			writeError(w, http.StatusForbidden, "account_disabled", "账号已被禁用，请联系管理员")
		case errors.Is(err, appaccount.ErrInvalidCredentials):
			writeError(w, http.StatusUnauthorized, "invalid_credentials", "用户名或密码错误")
		default:
			writeError(w, http.StatusInternalServerError, "internal", "login failed")
		}
		return
	}
	writeJSON(w, http.StatusOK, result)
}

// logout 吊销当前登录会话（jti）；预签发令牌没有服务端会话，直接返回 204。
func (h *Handler) logout(w http.ResponseWriter, r *http.Request) {
	principal, ok := r.Context().Value(principalContextKey{}).(auth.Principal)
	if !ok {
		writeError(w, http.StatusUnauthorized, "unauthorized", "missing or invalid credentials")
		return
	}
	if principal.TokenID != "" && h.accounts != nil {
		if err := h.accounts.Logout(r.Context(), principal.TokenID); err != nil {
			writeError(w, http.StatusInternalServerError, "internal", "logout failed")
			return
		}
	}
	w.WriteHeader(http.StatusNoContent)
}
