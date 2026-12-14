package ai

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	domain "github.com/huzibaile/metaweave/internal/domain/ai"
	domainmeta "github.com/huzibaile/metaweave/internal/domain/metadata"
)

type fakeDesignRepo struct {
	drafts map[string]*domain.DesignDraft
}

func (r *fakeDesignRepo) CreateDesignDraft(_ context.Context, draft *domain.DesignDraft) error {
	r.drafts[draft.ID] = draft
	return nil
}

func (r *fakeDesignRepo) GetDesignDraft(_ context.Context, id string) (*domain.DesignDraft, error) {
	draft, ok := r.drafts[id]
	if !ok {
		return nil, nil
	}
	copy := *draft
	return &copy, nil
}

func (r *fakeDesignRepo) UpdateDesignDraft(_ context.Context, draft *domain.DesignDraft) error {
	copy := *draft
	r.drafts[draft.ID] = &copy
	return nil
}

type fakeDesignGateway struct {
	json      map[string]any
	err       error
	lastReq   domain.CompletionRequest
	enabled   bool
	callCount int
}

func (g *fakeDesignGateway) Complete(_ context.Context, request domain.CompletionRequest) (domain.CompletionResponse, error) {
	g.lastReq = request
	g.callCount++
	if g.err != nil {
		return domain.CompletionResponse{}, g.err
	}
	return domain.CompletionResponse{JSON: g.json, Model: "fake-model"}, nil
}

func (g *fakeDesignGateway) Enabled() bool { return g.enabled }

type fakeDesignMetadata struct {
	exists   bool
	current  []byte
	installs int
	lastRaw  []byte
	instErr  error
	record   *domainmeta.InstallRecord
}

func (m *fakeDesignMetadata) PackageExists(context.Context, string) (bool, error) {
	return m.exists, nil
}
func (m *fakeDesignMetadata) CurrentManifest(context.Context, string) ([]byte, error) {
	return m.current, nil
}
func (m *fakeDesignMetadata) InstallManifest(_ context.Context, raw []byte, _ string) (*domainmeta.InstallRecord, error) {
	m.installs++
	m.lastRaw = raw
	if m.instErr != nil {
		return nil, m.instErr
	}
	if m.record == nil {
		m.record = &domainmeta.InstallRecord{RevisionID: "rev-1"}
	}
	return m.record, nil
}

func validDesignJSON(namespace string) map[string]any {
	return map[string]any{
		"apiVersion":  "metaweave/v1alpha1",
		"kind":        "PackageManifest",
		"namespace":   namespace,
		"name":        "Invoice",
		"packageKind": "application",
		"version":     "1.0.0",
		"description": "AI generated package",
		"resources": []any{
			map[string]any{
				"logicalId": "invoice",
				"name":      "Invoice",
				"kind":      "entity",
				"fields": []any{
					map[string]any{"logicalId": "title", "name": "Title", "type": "text", "required": true},
					map[string]any{"logicalId": "total", "name": "Total", "type": "decimal"},
				},
			},
		},
	}
}

func newDesignService(t *testing.T, gateway *fakeDesignGateway, metadata *fakeDesignMetadata) (*DesignService, *fakeDesignRepo) {
	t.Helper()
	repo := &fakeDesignRepo{drafts: make(map[string]*domain.DesignDraft)}
	now := time.Date(2026, 12, 13, 10, 0, 0, 0, time.UTC)
	svc := NewDesignService(repo, gateway, metadata, nil, WithDesignClock(func() time.Time { return now }))
	return svc, repo
}

func TestGenerateDesignDraftPersistsPendingProposal(t *testing.T) {
	gateway := &fakeDesignGateway{json: validDesignJSON("demo"), enabled: true}
	metadata := &fakeDesignMetadata{}
	svc, repo := newDesignService(t, gateway, metadata)

	draft, err := svc.GenerateDraft(context.Background(), "demo", "create an invoice app", "11111111-1111-4111-8111-111111111111")
	if err != nil {
		t.Fatalf("GenerateDraft: %v", err)
	}
	if draft.Status != domain.DesignDraftPending {
		t.Fatalf("status = %s, want pending", draft.Status)
	}
	if draft.Capability != DesignCapability || draft.PromptVersion != DesignPromptVersion || draft.Model != "fake-model" {
		t.Fatalf("unexpected metadata: %+v", draft)
	}
	if len(draft.Diff) != 1 || draft.Diff[0].Change != "resource.added" || draft.Diff[0].Resource != "invoice" {
		t.Fatalf("diff = %+v", draft.Diff)
	}
	if repo.drafts[draft.ID] == nil {
		t.Fatal("draft not persisted")
	}
	if gateway.lastReq.ExpectJSON != true || gateway.lastReq.Capability != DesignCapability {
		t.Fatalf("gateway request = %+v", gateway.lastReq)
	}
	if !strings.Contains(gateway.lastReq.System, "metaweave/v1alpha1") {
		t.Fatalf("system prompt missing manifest contract: %q", gateway.lastReq.System)
	}
	if draft.ProposalHash == "" || hashProposal(draft.Proposal) != draft.ProposalHash {
		t.Fatal("proposal hash not stable")
	}
}

func TestGenerateDesignDraftRejectsExistingNamespace(t *testing.T) {
	gateway := &fakeDesignGateway{json: validDesignJSON("demo"), enabled: true}
	metadata := &fakeDesignMetadata{exists: true}
	svc, _ := newDesignService(t, gateway, metadata)
	_, err := svc.GenerateDraft(context.Background(), "demo", "prompt", "11111111-1111-4111-8111-111111111111")
	if !errors.Is(err, domain.ErrInvalidInput) {
		t.Fatalf("err = %v, want ErrInvalidInput", err)
	}
	if gateway.callCount != 0 {
		t.Fatal("gateway must not be called for existing namespace")
	}
}

func TestGenerateDesignDraftRejectsInvalidManifest(t *testing.T) {
	bad := validDesignJSON("demo")
	bad["version"] = "not-semver"
	gateway := &fakeDesignGateway{json: bad, enabled: true}
	metadata := &fakeDesignMetadata{}
	svc, _ := newDesignService(t, gateway, metadata)
	_, err := svc.GenerateDraft(context.Background(), "demo", "prompt", "11111111-1111-4111-8111-111111111111")
	if !errors.Is(err, domain.ErrInvalidInput) {
		t.Fatalf("err = %v, want ErrInvalidInput", err)
	}
}

func TestGenerateDesignDraftRejectsNamespaceMismatch(t *testing.T) {
	gateway := &fakeDesignGateway{json: validDesignJSON("other"), enabled: true}
	svc, _ := newDesignService(t, gateway, &fakeDesignMetadata{})
	_, err := svc.GenerateDraft(context.Background(), "demo", "prompt", "11111111-1111-4111-8111-111111111111")
	if !errors.Is(err, domain.ErrInvalidInput) {
		t.Fatalf("err = %v, want ErrInvalidInput", err)
	}
}

func TestDesignDraftFourEyesAndApply(t *testing.T) {
	gateway := &fakeDesignGateway{json: validDesignJSON("demo"), enabled: true}
	metadata := &fakeDesignMetadata{}
	svc, _ := newDesignService(t, gateway, metadata)
	creator := "11111111-1111-4111-8111-111111111111"
	reviewer := "22222222-2222-4222-8222-222222222222"

	draft, err := svc.GenerateDraft(context.Background(), "demo", "prompt", creator)
	if err != nil {
		t.Fatalf("GenerateDraft: %v", err)
	}
	if _, err := svc.DecideDraft(context.Background(), draft.ID, creator, true, "", draft.ProposalHash); !errors.Is(err, domain.ErrDesignForbidden) {
		t.Fatalf("self approval err = %v, want ErrDesignForbidden", err)
	}
	if _, err := svc.ApplyDraft(context.Background(), draft.ID, reviewer); !errors.Is(err, domain.ErrDesignConflict) {
		t.Fatalf("apply before approval err = %v, want ErrDesignConflict", err)
	}

	approved, err := svc.DecideDraft(context.Background(), draft.ID, reviewer, true, "looks good", draft.ProposalHash)
	if err != nil {
		t.Fatalf("DecideDraft: %v", err)
	}
	if approved.Status != domain.DesignDraftApproved || approved.ReviewedBy != reviewer {
		t.Fatalf("approved = %+v", approved)
	}
	if _, err := svc.ApplyDraft(context.Background(), draft.ID, creator); !errors.Is(err, domain.ErrDesignForbidden) {
		t.Fatalf("non-approver apply err = %v, want ErrDesignForbidden", err)
	}
	applied, err := svc.ApplyDraft(context.Background(), draft.ID, reviewer)
	if err != nil {
		t.Fatalf("ApplyDraft: %v", err)
	}
	if applied.Status != domain.DesignDraftApplied || applied.RevisionID != "rev-1" {
		t.Fatalf("applied = %+v", applied)
	}
	if metadata.installs != 1 || len(metadata.lastRaw) == 0 {
		t.Fatalf("install calls = %d", metadata.installs)
	}
	if _, err := svc.ApplyDraft(context.Background(), draft.ID, reviewer); !errors.Is(err, domain.ErrDesignConflict) {
		t.Fatalf("double apply err = %v, want ErrDesignConflict", err)
	}
}

func TestDesignDraftHashMismatchAndRejection(t *testing.T) {
	gateway := &fakeDesignGateway{json: validDesignJSON("demo"), enabled: true}
	svc, _ := newDesignService(t, gateway, &fakeDesignMetadata{})
	creator := "11111111-1111-4111-8111-111111111111"
	reviewer := "22222222-2222-4222-8222-222222222222"
	draft, err := svc.GenerateDraft(context.Background(), "demo", "prompt", creator)
	if err != nil {
		t.Fatalf("GenerateDraft: %v", err)
	}
	if _, err := svc.DecideDraft(context.Background(), draft.ID, reviewer, true, "", "deadbeef"); !errors.Is(err, domain.ErrDesignConflict) {
		t.Fatalf("hash mismatch err = %v, want ErrDesignConflict", err)
	}
	rejected, err := svc.DecideDraft(context.Background(), draft.ID, reviewer, false, "not wanted", draft.ProposalHash)
	if err != nil {
		t.Fatalf("reject: %v", err)
	}
	if rejected.Status != domain.DesignDraftRejected {
		t.Fatalf("status = %s", rejected.Status)
	}
	if _, err := svc.ApplyDraft(context.Background(), draft.ID, reviewer); !errors.Is(err, domain.ErrDesignConflict) {
		t.Fatalf("apply rejected err = %v, want ErrDesignConflict", err)
	}
}

func TestDesignDraftDiffAgainstCurrentManifest(t *testing.T) {
	current := domainmeta.Manifest{
		APIVersion: "metaweave/v1alpha1", Kind: "Package", Namespace: "demo", Name: "Invoice",
		PackageKind: domainmeta.PackageKindApplication, Version: "1.0.0",
		Resources: []domainmeta.ManifestResource{{
			LogicalID: "invoice", Name: "Invoice", Kind: domainmeta.ResourceKindEntity,
			Fields: []domainmeta.ManifestField{
				{LogicalID: "title", Name: "Title", Type: domainmeta.FieldTypeText},
				{LogicalID: "old", Name: "Old", Type: domainmeta.FieldTypeText},
			},
		}},
	}
	raw, err := json.Marshal(current)
	if err != nil {
		t.Fatal(err)
	}
	next := validDesignJSON("demo")
	nextRaw, _ := json.Marshal(next)
	diff, err := buildDesignDiff(raw, nextRaw)
	if err != nil {
		t.Fatalf("buildDesignDiff: %v", err)
	}
	var added, removed bool
	for _, change := range diff {
		if change.Field == "total" && change.Change == "field.added" {
			added = true
		}
		if change.Field == "old" && change.Change == "field.removed" {
			removed = true
		}
	}
	if !added || !removed {
		t.Fatalf("diff = %+v", diff)
	}
}

func TestGenerateDesignDraftGatewayUnavailable(t *testing.T) {
	gateway := &fakeDesignGateway{enabled: false}
	svc, _ := newDesignService(t, gateway, &fakeDesignMetadata{})
	_, err := svc.GenerateDraft(context.Background(), "demo", "prompt", "11111111-1111-4111-8111-111111111111")
	if !errors.Is(err, domain.ErrUnavailable) {
		t.Fatalf("err = %v, want ErrUnavailable", err)
	}
	if gateway.callCount != 0 {
		t.Fatal("gateway must not be called when disabled")
	}
}

func TestApplyDesignDraftInstallFailureKeepsApproved(t *testing.T) {
	gateway := &fakeDesignGateway{json: validDesignJSON("demo"), enabled: true}
	metadata := &fakeDesignMetadata{instErr: errors.New("install rejected")}
	svc, _ := newDesignService(t, gateway, metadata)
	creator := "11111111-1111-4111-8111-111111111111"
	reviewer := "22222222-2222-4222-8222-222222222222"
	draft, err := svc.GenerateDraft(context.Background(), "demo", "prompt", creator)
	if err != nil {
		t.Fatalf("GenerateDraft: %v", err)
	}
	if _, err := svc.DecideDraft(context.Background(), draft.ID, reviewer, true, "", draft.ProposalHash); err != nil {
		t.Fatalf("DecideDraft: %v", err)
	}
	if _, err := svc.ApplyDraft(context.Background(), draft.ID, reviewer); err == nil {
		t.Fatal("expected install failure")
	}
	stored, err := svc.GetDraft(context.Background(), draft.ID)
	if err != nil {
		t.Fatalf("GetDraft: %v", err)
	}
	if stored.Status != domain.DesignDraftApproved {
		t.Fatalf("status = %s, want approved", stored.Status)
	}
}

func TestApplyDesignDraftRejectsNamespaceCreatedAfterApproval(t *testing.T) {
	gateway := &fakeDesignGateway{json: validDesignJSON("demo"), enabled: true}
	metadata := &fakeDesignMetadata{}
	svc, _ := newDesignService(t, gateway, metadata)
	creator := "11111111-1111-4111-8111-111111111111"
	reviewer := "22222222-2222-4222-8222-222222222222"
	draft, err := svc.GenerateDraft(context.Background(), "demo", "prompt", creator)
	if err != nil {
		t.Fatalf("GenerateDraft: %v", err)
	}
	if _, err := svc.DecideDraft(context.Background(), draft.ID, reviewer, true, "", draft.ProposalHash); err != nil {
		t.Fatalf("DecideDraft: %v", err)
	}
	metadata.exists = true
	if _, err := svc.ApplyDraft(context.Background(), draft.ID, reviewer); !errors.Is(err, domain.ErrDesignConflict) {
		t.Fatalf("err = %v, want ErrDesignConflict", err)
	}
	if metadata.installs != 0 {
		t.Fatal("install must not run when namespace now exists")
	}
}
