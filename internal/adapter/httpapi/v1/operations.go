package v1

import (
	"context"
	"crypto/subtle"
	"net/http"
	"strings"

	domainaudit "github.com/huzibaile/metaweave/internal/domain/audit"
	"github.com/huzibaile/metaweave/internal/platform/auth"
)

// operationsPrincipalID 是仅凭运维令牌调用系统接口时写入审计的
// 服务主体标识；用户 JWT 主体不参与运维接口的授权判定。
const operationsPrincipalID = "system:operations"

// handleOperations 在独立的 opsRouter 上注册运维接口。运维凭证与
// 用户会话凭证互不替代：这些路由不经过 authenticated 中间件。
func (h *Handler) handleOperations(pattern string, handler http.HandlerFunc) {
	h.opsRouter.HandleFunc(pattern, h.requireOperations(handler))
}

// requireOperations 保护系统级运维接口。未配置运维令牌时一律
// 拒绝（fail-closed）；令牌通过 Authorization: Bearer 或
// X-Operations-Token 提供，并与配置值做常量时间比较。
func (h *Handler) requireOperations(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if h.operationsToken == "" {
			writeError(w, http.StatusForbidden, "operations_disabled", "operations endpoints are disabled")
			return
		}
		// 显式 X-Operations-Token 优先：浏览器同时携带用户会话 Bearer 令牌与
		// 运维令牌时，Bearer 是登录身份，不应被误当作运维凭证。
		// 保留仅带 Authorization: Bearer <ops-token> 的脚本调用兼容。
		provided := strings.TrimSpace(r.Header.Get("X-Operations-Token"))
		if provided == "" {
			if header := strings.TrimSpace(r.Header.Get("Authorization")); header != "" {
				if scheme, token, ok := strings.Cut(header, " "); ok && strings.EqualFold(scheme, "Bearer") {
					provided = strings.TrimSpace(token)
				}
			}
		}
		if subtle.ConstantTimeCompare([]byte(provided), []byte(h.operationsToken)) != 1 {
			writeError(w, http.StatusForbidden, "operations_forbidden", "invalid operations token")
			return
		}
		// 运维令牌通过后注入服务主体，保证审计主体非空且不取自
		// 客户端可伪造的 X-Actor-ID。
		principal := auth.Principal{ID: operationsPrincipalID, Kind: auth.KindService}
		ctx := context.WithValue(r.Context(), principalContextKey{}, principal)
		next(w, r.WithContext(ctx))
	}
}

// writeOpsAudit 写入一条运维操作审计；审计不可用时调用方必须
// 拒绝执行该操作。
func (h *Handler) writeOpsAudit(ctx context.Context, record domainaudit.Record) error {
	if h.opsAudit == nil {
		return nil
	}
	return h.opsAudit.Write(ctx, record)
}
