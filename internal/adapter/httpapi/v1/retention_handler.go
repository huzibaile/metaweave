package v1

import (
	"context"
	"errors"
	"net/http"

	retentionsvc "github.com/huzibaile/metaweave/internal/app/retention"
	domainaudit "github.com/huzibaile/metaweave/internal/domain/audit"
	"github.com/huzibaile/metaweave/internal/domain/retention"
)

// RetentionService 是保留期清理的用例入口。
type RetentionService interface {
	Run(ctx context.Context) (retention.Report, error)
	Policy() retention.Policy
}

func (h *Handler) registerRetentionRoutes() {
	h.router.HandleFunc("POST /retention/run", h.requireOperations(h.runRetention))
}

// runRetention 执行一轮有界清理；策略未启用时拒绝而不是静默成功。
func (h *Handler) runRetention(w http.ResponseWriter, r *http.Request) {
	if h.retention == nil {
		writeError(w, http.StatusNotFound, "not_found", "retention is not configured")
		return
	}
	actorID := actor(r)
	if err := h.writeOpsAudit(r.Context(), domainaudit.Record{
		PrincipalID:  actorID,
		Action:       "retention.run.requested",
		ResourceKind: "system",
		Effect:       domainaudit.EffectAllow,
	}); err != nil {
		writeError(w, http.StatusInternalServerError, "audit_failed", "retention audit failed")
		return
	}
	report, err := h.retention.Run(r.Context())
	if err != nil {
		if errors.Is(err, retentionsvc.ErrDisabled) {
			writeError(w, http.StatusConflict, "retention_disabled", "no retention period is configured")
			return
		}
		writeError(w, http.StatusInternalServerError, "internal_error", "retention run failed")
		return
	}
	_ = h.writeOpsAudit(r.Context(), domainaudit.Record{
		PrincipalID:  actorID,
		Action:       "retention.run.completed",
		ResourceKind: "system",
		Effect:       domainaudit.EffectAllow,
		After: map[string]any{
			"auditDeleted":     report.AuditDeleted,
			"executionDeleted": report.ExecutionDeleted,
			"outboxDeleted":    report.OutboxDeleted,
			"documentDeleted":  report.DocumentDeleted,
		},
	})
	writeJSON(w, http.StatusOK, report)
}
