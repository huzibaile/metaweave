package v1

import (
	"context"
	"crypto/subtle"
	"net/http"
	"strings"

	domainaudit "github.com/huzibaile/metaweave/internal/domain/audit"
)

// requireOperations 保护系统级运维接口。未配置运维令牌时一律
// 拒绝（fail-closed）；令牌通过 Authorization: Bearer 或
// X-Operations-Token 提供，并与配置值做常量时间比较。
func (h *Handler) requireOperations(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if h.operationsToken == "" {
			writeError(w, http.StatusForbidden, "operations_disabled", "operations endpoints are disabled")
			return
		}
		provided := ""
		if header := strings.TrimSpace(r.Header.Get("Authorization")); header != "" {
			if scheme, token, ok := strings.Cut(header, " "); ok && strings.EqualFold(scheme, "Bearer") {
				provided = strings.TrimSpace(token)
			}
		}
		if provided == "" {
			provided = strings.TrimSpace(r.Header.Get("X-Operations-Token"))
		}
		if subtle.ConstantTimeCompare([]byte(provided), []byte(h.operationsToken)) != 1 {
			writeError(w, http.StatusForbidden, "operations_forbidden", "invalid operations token")
			return
		}
		next(w, r)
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
