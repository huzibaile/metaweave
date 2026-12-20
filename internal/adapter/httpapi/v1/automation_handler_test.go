package v1

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	appautomation "github.com/huzibaile/metaweave/internal/app/automation"
	domainautomation "github.com/huzibaile/metaweave/internal/domain/automation"
)

const (
	automationOtherActorID = "22222222-2222-2222-2222-222222222222"
	automationMissingJobID = "33333333-3333-3333-3333-333333333333"
)

// newAutomationTestHandler 只构造自动化所需的最小 Handler，不依赖 NewHandler
// 的 central wiring；这样在 handler.go 尚未登记路由时测试也能独立编译运行。
func newAutomationTestHandler(svc AutomationService) http.Handler {
	h := &Handler{router: http.NewServeMux()}
	h.registerAutomationRoutes(svc)
	return h.router
}

func automationRequest(h http.Handler, method, path, actor, key, body string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(method, path, strings.NewReader(body))
	if actor != "" {
		request.Header.Set("X-Actor-ID", actor)
	}
	if body != "" {
		request.Header.Set("Content-Type", "application/json")
	}
	if key != "" {
		request.Header.Set("Idempotency-Key", key)
	}
	recorder := httptest.NewRecorder()
	h.ServeHTTP(recorder, request)
	return recorder
}

func decodeAutomationError(t *testing.T, recorder *httptest.ResponseRecorder) errorResponse {
	t.Helper()
	var response errorResponse
	if err := json.Unmarshal(recorder.Body.Bytes(), &response); err != nil {
		t.Fatalf("error response is not JSON: %v; body=%q", err, recorder.Body.String())
	}
	return response
}

func constAutomationClock() time.Time {
	return time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
}

func TestAutomationHandlerLifecycleWithRealService(t *testing.T) {
	store := appautomation.NewMemoryStore()
	svc := appautomation.NewService(store, nil, appautomation.Options{Now: constAutomationClock})
	handler := newAutomationTestHandler(svc)

	body := `{
		"name":"greet",
		"dsl":[
			{"op":"set","var":"greeting","value":"hello"},
			{"op":"concat","var":"all","left":{"var":"greeting"},"right":{"input":"who"}},
			{"op":"assert","left":{"var":"all"},"right":"hello world"}
		],
		"input":{"who":"world"}
	}`
	recorder := automationRequest(handler, http.MethodPost, "/automation/jobs", testActorID, "  key-1  ", body)
	if recorder.Code != http.StatusAccepted {
		t.Fatalf("submit status = %d, want 202; body=%s", recorder.Code, recorder.Body.String())
	}
	var submitted domainautomation.Job
	if err := json.Unmarshal(recorder.Body.Bytes(), &submitted); err != nil {
		t.Fatalf("decode submitted job: %v", err)
	}
	if submitted.ID == "" || submitted.Status != domainautomation.StatusQueued || submitted.Progress != 0 {
		t.Fatalf("unexpected submitted job: %+v", submitted)
	}
	if submitted.PrincipalID != testActorID || submitted.Name != "greet" {
		t.Fatalf("submit principal/name = %q/%q", submitted.PrincipalID, submitted.Name)
	}
	if submitted.MaxAttempts != 1 || submitted.TimeoutMS != domainautomation.DefaultTimeoutMS || submitted.Attempt != 0 {
		t.Fatalf("unexpected defaults: attempts=%d timeout=%d attempt=%d", submitted.MaxAttempts, submitted.TimeoutMS, submitted.Attempt)
	}

	// Same principal + trimmed key + identical request returns the original job.
	replay := automationRequest(handler, http.MethodPost, "/automation/jobs", testActorID, "key-1", body)
	if replay.Code != http.StatusAccepted {
		t.Fatalf("replay status = %d, want 202; body=%s", replay.Code, replay.Body.String())
	}
	var replayed domainautomation.Job
	if err := json.Unmarshal(replay.Body.Bytes(), &replayed); err != nil {
		t.Fatalf("decode replayed job: %v", err)
	}
	if replayed.ID != submitted.ID {
		t.Fatalf("idempotent replay id = %q, want %q", replayed.ID, submitted.ID)
	}

	conflict := automationRequest(handler, http.MethodPost, "/automation/jobs", testActorID, "key-1", strings.Replace(body, `"name":"greet"`, `"name":"different"`, 1))
	if conflict.Code != http.StatusConflict {
		t.Fatalf("conflict status = %d, want 409; body=%s", conflict.Code, conflict.Body.String())
	}
	if response := decodeAutomationError(t, conflict); response.Code != "idempotency_conflict" {
		t.Fatalf("conflict code = %q", response.Code)
	}

	withoutActor := automationRequest(handler, http.MethodPost, "/automation/jobs", "", "", body)
	if withoutActor.Code != http.StatusBadRequest {
		t.Fatalf("missing actor status = %d, want 400", withoutActor.Code)
	}
	if response := decodeAutomationError(t, withoutActor); response.Code != "invalid_actor" {
		t.Fatalf("missing actor code = %q", response.Code)
	}

	detail := automationRequest(handler, http.MethodGet, "/automation/jobs/"+submitted.ID, testActorID, "", "")
	if detail.Code != http.StatusOK {
		t.Fatalf("detail status = %d, want 200; body=%s", detail.Code, detail.Body.String())
	}
	var detailed domainautomation.Job
	if err := json.Unmarshal(detail.Body.Bytes(), &detailed); err != nil {
		t.Fatalf("decode detail: %v", err)
	}
	if detailed.ID != submitted.ID || len(detailed.DSL) == 0 || detailed.DSL[0] != '[' {
		t.Fatalf("detail did not include the original DSL: %+v", detailed)
	}
	if detailed.Input["who"] == nil {
		t.Fatalf("detail did not include normalized input: %+v", detailed.Input)
	}

	foreignDetail := automationRequest(handler, http.MethodGet, "/automation/jobs/"+submitted.ID, automationOtherActorID, "", "")
	if foreignDetail.Code != http.StatusForbidden {
		t.Fatalf("foreign detail status = %d, want 403; body=%s", foreignDetail.Code, foreignDetail.Body.String())
	}
	if response := decodeAutomationError(t, foreignDetail); response.Code != "forbidden" {
		t.Fatalf("foreign detail code = %q", response.Code)
	}
	missing := automationRequest(handler, http.MethodGet, "/automation/jobs/"+automationMissingJobID, testActorID, "", "")
	if missing.Code != http.StatusNotFound {
		t.Fatalf("missing detail status = %d, want 404; body=%s", missing.Code, missing.Body.String())
	}
	if response := decodeAutomationError(t, missing); response.Code != "not_found" {
		t.Fatalf("missing detail code = %q", response.Code)
	}

	foreignCancel := automationRequest(handler, http.MethodPost, "/automation/jobs/"+submitted.ID+"/cancel", automationOtherActorID, "", "")
	if foreignCancel.Code != http.StatusForbidden {
		t.Fatalf("foreign cancel status = %d, want 403; body=%s", foreignCancel.Code, foreignCancel.Body.String())
	}
	cancel := automationRequest(handler, http.MethodPost, "/automation/jobs/"+submitted.ID+"/cancel", testActorID, "", "")
	if cancel.Code != http.StatusOK {
		t.Fatalf("cancel status = %d, want 200; body=%s", cancel.Code, cancel.Body.String())
	}
	var canceled domainautomation.Job
	if err := json.Unmarshal(cancel.Body.Bytes(), &canceled); err != nil {
		t.Fatalf("decode canceled job: %v", err)
	}
	if canceled.ID != submitted.ID || canceled.Status != domainautomation.StatusCanceled {
		t.Fatalf("unexpected canceled job: %+v", canceled)
	}
	repeatCancel := automationRequest(handler, http.MethodPost, "/automation/jobs/"+submitted.ID+"/cancel", testActorID, "", "")
	if repeatCancel.Code != http.StatusOK {
		t.Fatalf("repeat cancel status = %d, want 200", repeatCancel.Code)
	}
	var repeatCanceled domainautomation.Job
	if err := json.Unmarshal(repeatCancel.Body.Bytes(), &repeatCanceled); err != nil {
		t.Fatalf("decode repeat canceled job: %v", err)
	}
	if repeatCanceled.Status != domainautomation.StatusCanceled || repeatCanceled.ID != submitted.ID {
		t.Fatalf("unexpected repeat canceled job: %+v", repeatCanceled)
	}

	// Lists are principal-scoped, wrapped in {"items":[...]}, and projected.
	list := automationRequest(handler, http.MethodGet, "/automation/jobs", testActorID, "", "")
	if list.Code != http.StatusOK {
		t.Fatalf("list status = %d, want 200; body=%s", list.Code, list.Body.String())
	}
	var listEnvelope struct {
		Items []json.RawMessage `json:"items"`
	}
	if err := json.Unmarshal(list.Body.Bytes(), &listEnvelope); err != nil {
		t.Fatalf("decode list envelope: %v", err)
	}
	if len(listEnvelope.Items) != 1 {
		t.Fatalf("owner list length = %d, want 1; body=%s", len(listEnvelope.Items), list.Body.String())
	}
	var listed domainautomation.Job
	if err := json.Unmarshal(listEnvelope.Items[0], &listed); err != nil {
		t.Fatalf("decode listed job: %v", err)
	}
	if listed.ID != submitted.ID ||
		(len(listed.DSL) > 0 && string(listed.DSL) != "null") ||
		listed.Input != nil || listed.Result != nil {
		t.Fatalf("list must project out DSL/input/result: %+v", listed)
	}
	if strings.Contains(list.Body.String(), `"who"`) || strings.Contains(list.Body.String(), `"greeting"`) {
		t.Fatalf("list leaked DSL/input payload: %s", list.Body.String())
	}
	foreignList := automationRequest(handler, http.MethodGet, "/automation/jobs", automationOtherActorID, "", "")
	if foreignList.Code != http.StatusOK {
		t.Fatalf("foreign list status = %d, want 200; body=%s", foreignList.Code, foreignList.Body.String())
	}
	var foreignEnvelope struct {
		Items []json.RawMessage `json:"items"`
	}
	if err := json.Unmarshal(foreignList.Body.Bytes(), &foreignEnvelope); err != nil {
		t.Fatalf("decode foreign list: %v", err)
	}
	if len(foreignEnvelope.Items) != 0 {
		t.Fatalf("foreign list leaked %d jobs", len(foreignEnvelope.Items))
	}

	filtered := automationRequest(handler, http.MethodGet, "/automation/jobs?status=canceled&limit=5&offset=1", testActorID, "", "")
	if filtered.Code != http.StatusOK {
		t.Fatalf("filtered list status = %d, want 200; body=%s", filtered.Code, filtered.Body.String())
	}
	for _, path := range []string{
		"/automation/jobs?status=unknown",
		"/automation/jobs?limit=abc",
		"/automation/jobs?limit=101",
		"/automation/jobs?offset=-1",
	} {
		invalid := automationRequest(handler, http.MethodGet, path, testActorID, "", "")
		if invalid.Code != http.StatusBadRequest {
			t.Fatalf("invalid query %q status = %d, want 400; body=%s", path, invalid.Code, invalid.Body.String())
		}
		if response := decodeAutomationError(t, invalid); response.Code != "invalid_input" {
			t.Fatalf("invalid query %q code = %q", path, response.Code)
		}
	}
}

func TestAutomationHandlerRejectsMalformedAndUnsafeBodies(t *testing.T) {
	store := appautomation.NewMemoryStore()
	svc := appautomation.NewService(store, nil, appautomation.Options{Now: constAutomationClock})
	handler := newAutomationTestHandler(svc)
	validDSL := `[{"op":"set","var":"x","value":1}]`

	tests := []struct {
		name        string
		contentType string
		body        string
		wantCode    string
		wantMessage string
	}{
		{
			name:        "missing content type",
			contentType: "",
			body:        `{"name":"x","dsl":` + validDSL + `}`,
			wantCode:    "invalid_input",
		},
		{
			name:        "unknown top-level field",
			contentType: "application/json",
			body:        `{"name":"x","dsl":` + validDSL + `,"script":"rm -rf /"}`,
			wantCode:    "invalid_input",
		},
		{
			name:        "unknown dsl step field reaches static validation",
			contentType: "application/json",
			body:        `{"name":"x","dsl":[{"op":"set","var":"x","value":1,"code":"exec"}]}`,
			wantCode:    "invalid_input",
			wantMessage: "unknown field",
		},
		{
			name:        "unsafe dsl op reaches static validation",
			contentType: "application/json",
			body:        `{"name":"x","dsl":[{"op":"exec","command":"whoami"}]}`,
			wantCode:    "invalid_input",
			wantMessage: "unsupported op",
		},
		{
			name:        "multiple json values",
			contentType: "application/json",
			body:        `{"name":"x","dsl":` + validDSL + `}{"name":"y","dsl":` + validDSL + `}`,
			wantCode:    "invalid_input",
		},
		{
			name:        "malformed json",
			contentType: "application/json",
			body:        `{"name":`,
			wantCode:    "invalid_input",
		},
		{
			name:        "json array instead of object",
			contentType: "application/json",
			body:        `[{"op":"set","var":"x","value":1}]`,
			wantCode:    "invalid_input",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			request := httptest.NewRequest(http.MethodPost, "/automation/jobs", bytes.NewBufferString(tc.body))
			request.Header.Set("X-Actor-ID", testActorID)
			if tc.contentType != "" {
				request.Header.Set("Content-Type", tc.contentType)
			}
			recorder := httptest.NewRecorder()
			handler.ServeHTTP(recorder, request)
			if recorder.Code != http.StatusBadRequest {
				t.Fatalf("status = %d, want 400; body=%s", recorder.Code, recorder.Body.String())
			}
			response := decodeAutomationError(t, recorder)
			if response.Code != tc.wantCode {
				t.Fatalf("error code = %q, want %q", response.Code, tc.wantCode)
			}
			if tc.wantMessage != "" && !strings.Contains(response.Message, tc.wantMessage) {
				t.Fatalf("error message = %q, want it to contain %q", response.Message, tc.wantMessage)
			}
		})
	}

	// Invalid actor must be rejected before decoding or calling the service.
	request := httptest.NewRequest(http.MethodPost, "/automation/jobs", strings.NewReader(`{"name":"x","dsl":`+validDSL+`}`))
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("X-Actor-ID", "not-a-uuid")
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("invalid actor status = %d, want 400", recorder.Code)
	}
	if response := decodeAutomationError(t, recorder); response.Code != "invalid_actor" {
		t.Fatalf("invalid actor code = %q", response.Code)
	}
}

type automationServiceStub struct {
	submitErr    error
	getErr       error
	listErr      error
	cancelErr    error
	submitResult *domainautomation.Job
	listResult   []domainautomation.Job

	submitCalls int
	lastActor   string
	lastKey     string
	lastRequest appautomation.SubmitRequest
	lastFilter  domainautomation.ListFilter
}

func (s *automationServiceStub) Submit(_ context.Context, principalID, idempotencyKey string, request appautomation.SubmitRequest) (*domainautomation.Job, error) {
	s.submitCalls++
	s.lastActor = principalID
	s.lastKey = idempotencyKey
	s.lastRequest = request
	if s.submitErr != nil {
		return nil, s.submitErr
	}
	if s.submitResult != nil {
		return s.submitResult, nil
	}
	return &domainautomation.Job{ID: "job-stub", PrincipalID: principalID, Name: request.Name, Status: domainautomation.StatusQueued}, nil
}

func (s *automationServiceStub) Get(_ context.Context, _ string, _ string) (*domainautomation.Job, error) {
	if s.getErr != nil {
		return nil, s.getErr
	}
	return &domainautomation.Job{ID: "job-stub", Status: domainautomation.StatusQueued}, nil
}

func (s *automationServiceStub) List(_ context.Context, _ string, filter domainautomation.ListFilter) ([]domainautomation.Job, error) {
	s.lastFilter = filter
	if s.listErr != nil {
		return nil, s.listErr
	}
	return s.listResult, nil
}

func (s *automationServiceStub) Cancel(_ context.Context, _ string, _ string) (*domainautomation.Job, error) {
	if s.cancelErr != nil {
		return nil, s.cancelErr
	}
	return &domainautomation.Job{ID: "job-stub", Status: domainautomation.StatusCanceled}, nil
}

func TestAutomationHandlerMapsDomainErrors(t *testing.T) {
	tests := []struct {
		name     string
		err      error
		wantCode int
		wantErr  string
	}{
		{name: "invalid input", err: domainautomation.ErrInvalidInput, wantCode: http.StatusBadRequest, wantErr: "invalid_input"},
		{name: "forbidden", err: domainautomation.ErrForbidden, wantCode: http.StatusForbidden, wantErr: "forbidden"},
		{name: "not found", err: domainautomation.ErrNotFound, wantCode: http.StatusNotFound, wantErr: "not_found"},
		{name: "idempotency conflict", err: domainautomation.ErrIdempotencyConflict, wantCode: http.StatusConflict, wantErr: "idempotency_conflict"},
		{name: "quota", err: domainautomation.ErrQuotaExceeded, wantCode: http.StatusTooManyRequests, wantErr: "quota_exceeded"},
		{name: "internal", err: errors.New("secret database connection string"), wantCode: http.StatusInternalServerError, wantErr: "internal_error"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			stub := &automationServiceStub{getErr: tc.err}
			handler := newAutomationTestHandler(stub)
			recorder := automationRequest(handler, http.MethodGet, "/automation/jobs/"+automationMissingJobID, testActorID, "", "")
			if recorder.Code != tc.wantCode {
				t.Fatalf("status = %d, want %d; body=%s", recorder.Code, tc.wantCode, recorder.Body.String())
			}
			response := decodeAutomationError(t, recorder)
			if response.Code != tc.wantErr {
				t.Fatalf("code = %q, want %q", response.Code, tc.wantErr)
			}
			if tc.wantCode == http.StatusInternalServerError && strings.Contains(recorder.Body.String(), "secret") {
				t.Fatalf("internal error leaked implementation detail: %s", recorder.Body.String())
			}
		})
	}
}

func TestAutomationHandlerForwardsSubmitAndListArguments(t *testing.T) {
	stub := &automationServiceStub{}
	handler := newAutomationTestHandler(stub)

	body := `{"name":"job","dsl":[{"op":"set","var":"x","value":2}],"input":{"who":"world"},"maxAttempts":2,"timeoutMs":5000}`
	recorder := automationRequest(handler, http.MethodPost, "/automation/jobs", testActorID, "  key-1  ", body)
	if recorder.Code != http.StatusAccepted {
		t.Fatalf("status = %d, want 202; body=%s", recorder.Code, recorder.Body.String())
	}
	if stub.submitCalls != 1 || stub.lastActor != testActorID || stub.lastKey != "key-1" {
		t.Fatalf("service args = calls:%d actor:%q key:%q", stub.submitCalls, stub.lastActor, stub.lastKey)
	}
	if stub.lastRequest.Name != "job" || stub.lastRequest.MaxAttempts != 2 || stub.lastRequest.TimeoutMS != 5000 {
		t.Fatalf("decoded request = %+v", stub.lastRequest)
	}
	if !strings.Contains(string(stub.lastRequest.DSL), `"value":2`) {
		t.Fatalf("DSL was not forwarded intact: %s", stub.lastRequest.DSL)
	}
	if string(stub.lastRequest.Input["who"]) != `"world"` {
		t.Fatalf("input was not forwarded intact: %s", stub.lastRequest.Input["who"])
	}

	// A quota error from Submit must map to 429 as well.
	stub.submitErr = domainautomation.ErrQuotaExceeded
	quota := automationRequest(handler, http.MethodPost, "/automation/jobs", testActorID, "key-2", body)
	if quota.Code != http.StatusTooManyRequests {
		t.Fatalf("quota status = %d, want 429; body=%s", quota.Code, quota.Body.String())
	}
	if response := decodeAutomationError(t, quota); response.Code != "quota_exceeded" {
		t.Fatalf("quota code = %q", response.Code)
	}

	// Valid query parameters are parsed and normalized before reaching the service.
	listed := automationRequest(handler, http.MethodGet, "/automation/jobs?status=running&limit=10&offset=2", testActorID, "", "")
	if listed.Code != http.StatusOK {
		t.Fatalf("list status = %d, want 200; body=%s", listed.Code, listed.Body.String())
	}
	if stub.lastFilter.Status != domainautomation.StatusRunning || stub.lastFilter.Limit != 10 || stub.lastFilter.Offset != 2 {
		t.Fatalf("forwarded filter = %+v", stub.lastFilter)
	}
	if strings.TrimSpace(listed.Body.String()) != `{"items":[]}` {
		t.Fatalf("nil list must serialize as empty items array, got %s", listed.Body.String())
	}

	// A cursoring filter is normalized with the domain default limit.
	defaulted := automationRequest(handler, http.MethodGet, "/automation/jobs", testActorID, "", "")
	if defaulted.Code != http.StatusOK {
		t.Fatalf("default list status = %d, want 200", defaulted.Code)
	}
	if stub.lastFilter.Limit != domainautomation.DefaultListLimit {
		t.Fatalf("default filter limit = %d, want %d", stub.lastFilter.Limit, domainautomation.DefaultListLimit)
	}

	// List/Cancel errors use the same error mapping.
	stub.listErr = domainautomation.ErrForbidden
	if response := automationRequest(handler, http.MethodGet, "/automation/jobs", testActorID, "", ""); response.Code != http.StatusForbidden {
		t.Fatalf("list forbidden status = %d, want 403", response.Code)
	}
	stub.cancelErr = domainautomation.ErrNotFound
	if response := automationRequest(handler, http.MethodPost, "/automation/jobs/"+automationMissingJobID+"/cancel", testActorID, "", ""); response.Code != http.StatusNotFound {
		t.Fatalf("cancel missing status = %d, want 404", response.Code)
	}
}

func TestAutomationRoutesAbsentWhenServiceIsNil(t *testing.T) {
	handler := newAutomationTestHandler(nil)
	recorder := automationRequest(handler, http.MethodGet, "/automation/jobs", testActorID, "", "")
	if recorder.Code != http.StatusNotFound {
		t.Fatalf("unregistered automation route status = %d, want 404", recorder.Code)
	}
}
