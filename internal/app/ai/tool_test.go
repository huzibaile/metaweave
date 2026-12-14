package ai

import (
	"context"
	"errors"
	"strings"
	"testing"

	domain "github.com/huzibaile/metaweave/internal/domain/ai"
	domainaudit "github.com/huzibaile/metaweave/internal/domain/audit"
)

type fakeTool struct {
	name   string
	result ToolResult
	err    error
	calls  int
	args   map[string]any
}

func (t *fakeTool) Name() string { return t.name }

func (t *fakeTool) Execute(_ context.Context, _ string, args map[string]any) (ToolResult, error) {
	t.calls++
	t.args = args
	return t.result, t.err
}

type fakeMetrics struct {
	labels []map[string]string
}

func (m *fakeMetrics) Inc(_ string, _ string, labels map[string]string) {
	m.labels = append(m.labels, labels)
}

func TestInvokeExecutesWhitelistedToolAndInjectsResult(t *testing.T) {
	repo := newFakeRepository()
	gateway := &fakeGateway{response: domain.CompletionResponse{
		JSON: map[string]any{"label": "repair"}, Text: `{"label":"repair"}`,
	}}
	service, _, audit := newTestService(t, repo, gateway)
	tool := &fakeTool{name: ToolDocumentLookup, result: ToolResult{
		Text: `{"id":"doc-1","data":{"name":"A"}}`, Citations: []string{"doc-1"},
	}}
	metrics := &fakeMetrics{}
	service.tools[tool.Name()] = tool
	service.metrics = metrics

	definition := testDefinition()
	definition.Tools = []string{ToolDocumentLookup}
	registered, err := service.RegisterAction(context.Background(), definition, "admin")
	if err != nil {
		t.Fatalf("register action: %v", err)
	}

	invocation, err := service.Invoke(context.Background(), registered.Name, "", "user-1", map[string]any{"text": "设备异响"}, true)
	if err != nil {
		t.Fatalf("invoke: %v", err)
	}
	if tool.calls != 1 {
		t.Fatalf("expected 1 tool call, got %d", tool.calls)
	}
	if !strings.Contains(gateway.request.System, "工具 document_lookup") ||
		!strings.Contains(gateway.request.System, `"name":"A"`) {
		t.Fatalf("tool result not injected: %s", gateway.request.System)
	}
	if len(invocation.Citations) != 1 || invocation.Citations[0] != "doc-1" {
		t.Fatalf("unexpected citations: %v", invocation.Citations)
	}
	if invocation.Status != domain.StatusSucceeded || invocation.Degraded {
		t.Fatalf("unexpected status: %s degraded=%v", invocation.Status, invocation.Degraded)
	}
	if !hasAudit(audit.records, "ai.tool.execute", domainaudit.EffectAllow) {
		t.Fatalf("tool execution not audited: %+v", audit.records)
	}
	if !hasMetric(metrics.labels, "document_lookup", "success") {
		t.Fatalf("tool metric not recorded: %+v", metrics.labels)
	}
}

func TestInvokeToolForbiddenDeniesBeforeModelCall(t *testing.T) {
	repo := newFakeRepository()
	gateway := &fakeGateway{}
	service, _, _ := newTestService(t, repo, gateway)
	service.tools[ToolDocumentLookup] = &fakeTool{name: ToolDocumentLookup, err: domain.ErrForbidden}

	definition := testDefinition()
	definition.Tools = []string{ToolDocumentLookup}
	registered, err := service.RegisterAction(context.Background(), definition, "admin")
	if err != nil {
		t.Fatalf("register action: %v", err)
	}
	if _, err := service.Invoke(context.Background(), registered.Name, "", "user-1", map[string]any{"text": "x"}, true); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("expected forbidden, got %v", err)
	}
	if gateway.calls != 0 {
		t.Fatalf("model must not be called after tool denial, calls=%d", gateway.calls)
	}
}

func TestInvokeToolFailureDegradesButContinues(t *testing.T) {
	repo := newFakeRepository()
	gateway := &fakeGateway{response: domain.CompletionResponse{
		JSON: map[string]any{"label": "repair"}, Text: `{"label":"repair"}`,
	}}
	service, _, audit := newTestService(t, repo, gateway)
	service.tools[ToolDocumentLookup] = &fakeTool{name: ToolDocumentLookup, err: errors.New("lookup unavailable")}

	definition := testDefinition()
	definition.Tools = []string{ToolDocumentLookup}
	registered, err := service.RegisterAction(context.Background(), definition, "admin")
	if err != nil {
		t.Fatalf("register action: %v", err)
	}
	invocation, err := service.Invoke(context.Background(), registered.Name, "", "user-1", map[string]any{"text": "x"}, true)
	if err != nil {
		t.Fatalf("invoke: %v", err)
	}
	if invocation.Status != domain.StatusSucceeded || !invocation.Degraded {
		t.Fatalf("expected degraded success, got %s degraded=%v", invocation.Status, invocation.Degraded)
	}
	if !hasAudit(audit.records, "ai.tool.execute", domainaudit.EffectError) {
		t.Fatalf("tool failure not audited: %+v", audit.records)
	}
	if gateway.calls != 1 {
		t.Fatalf("model should still be called once, got %d", gateway.calls)
	}
}

func TestRegisterActionRejectsUnknownOrExcessiveTools(t *testing.T) {
	service, _, _ := newTestService(t, newFakeRepository(), &fakeGateway{})
	unknown := testDefinition()
	unknown.Tools = []string{"shell"}
	if _, err := service.RegisterAction(context.Background(), unknown, "admin"); !errors.Is(err, domain.ErrInvalidInput) {
		t.Fatalf("expected invalid input for unknown tool, got %v", err)
	}
	excessive := testDefinition()
	excessive.Tools = []string{ToolKnowledge, ToolDocumentLookup, ToolKnowledge}
	if _, err := service.RegisterAction(context.Background(), excessive, "admin"); !errors.Is(err, domain.ErrInvalidInput) {
		t.Fatalf("expected invalid input for too many tools, got %v", err)
	}
}

func TestToolResultTextTruncates(t *testing.T) {
	text := toolResultText(strings.Repeat("中", maxToolOutputBytes))
	if len(text) <= maxToolOutputBytes || !strings.Contains(text, "截断") {
		t.Fatalf("expected truncated output, len=%d", len(text))
	}
}

func hasAudit(records []domainaudit.Record, action, effect string) bool {
	for _, record := range records {
		if record.Action == action && record.Effect == effect {
			return true
		}
	}
	return false
}

func hasMetric(labels []map[string]string, tool, result string) bool {
	for _, label := range labels {
		if label["tool"] == tool && label["result"] == result {
			return true
		}
	}
	return false
}

var _ PermissionDecider = (*fakePermission)(nil)

func TestInvokeRecordsQuotaRejectionMetric(t *testing.T) {
	repo := newFakeRepository()
	gateway := &fakeGateway{response: domain.CompletionResponse{JSON: map[string]any{"label": "ok"}, Text: `{"label":"ok"}`}}
	service, _, _ := newTestService(t, repo, gateway)
	metrics := &fakeMetrics{}
	service.metrics = metrics
	definition := testDefinition()
	definition.QuotaPerMinute = 1
	registered, err := service.RegisterAction(context.Background(), definition, "admin")
	if err != nil {
		t.Fatalf("register action: %v", err)
	}
	if _, err := service.Invoke(context.Background(), registered.Name, "", "user-1", map[string]any{"text": "x"}, true); err != nil {
		t.Fatalf("first invoke: %v", err)
	}
	if _, err := service.Invoke(context.Background(), registered.Name, "", "user-1", map[string]any{"text": "x"}, true); !errors.Is(err, domain.ErrQuotaExceeded) {
		t.Fatalf("expected quota exceeded, got %v", err)
	}
	found := false
	for _, label := range metrics.labels {
		if label["result"] == "rejected" {
			found = true
		}
	}
	if !found {
		t.Fatalf("quota rejection metric not recorded: %+v", metrics.labels)
	}
}
