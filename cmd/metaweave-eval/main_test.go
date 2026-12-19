package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestRunEvaluatesSuiteAgainstProvider(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/chat/completions" {
			t.Fatalf("path = %s", r.URL.Path)
		}
		var request struct {
			Model string `json:"model"`
		}
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			t.Fatalf("decode request: %v", err)
		}
		if request.Model != "test-model" {
			t.Fatalf("model = %s", request.Model)
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{
			"model": "test-model",
			"choices": []map[string]any{{
				"message": map[string]string{"role": "assistant", "content": `{"category":"billing","priority":"high"}`},
			}},
			"usage": map[string]int{"prompt_tokens": 10, "completion_tokens": 5},
		})
	}))
	defer server.Close()

	dir := t.TempDir()
	suitePath := filepath.Join(dir, "suite.json")
	reportPath := filepath.Join(dir, "report.json")
	if err := os.WriteFile(suitePath, []byte(`{
		"name": "ticket",
		"capability": "text.classify",
		"cases": [{"id": "c1", "input": "invoice is wrong", "jsonKeys": ["category", "priority"]}]
	}`), 0o644); err != nil {
		t.Fatalf("write suite: %v", err)
	}

	failed, err := run([]string{"-suite", suitePath, "-base-url", server.URL, "-model", "test-model", "-report", reportPath})
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if failed {
		t.Fatal("expected suite to pass")
	}
	payload, err := os.ReadFile(reportPath)
	if err != nil {
		t.Fatalf("read report: %v", err)
	}
	var report struct {
		Total  int `json:"total"`
		Passed int `json:"passed"`
		Failed int `json:"failed"`
	}
	if err := json.Unmarshal(payload, &report); err != nil {
		t.Fatalf("decode report: %v", err)
	}
	if report.Total != 1 || report.Passed != 1 || report.Failed != 0 {
		t.Fatalf("report = %+v", report)
	}
}

func TestRunMarksAssertionFailures(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{{
				"message": map[string]string{"role": "assistant", "content": "no structured output"},
			}},
		})
	}))
	defer server.Close()

	dir := t.TempDir()
	suitePath := filepath.Join(dir, "suite.json")
	if err := os.WriteFile(suitePath, []byte(`{
		"name": "ticket",
		"capability": "text.classify",
		"cases": [{"id": "c1", "input": "x", "expectJson": true}]
	}`), 0o644); err != nil {
		t.Fatalf("write suite: %v", err)
	}
	failed, err := run([]string{"-suite", suitePath, "-base-url", server.URL, "-model", "test-model"})
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if !failed {
		t.Fatal("expected suite to fail")
	}
}

func TestRunRequiresFlags(t *testing.T) {
	if _, err := run([]string{}); err == nil {
		t.Fatal("expected missing flags to be rejected")
	}
}

func TestRunComputesCostAndPersistsEvalRun(t *testing.T) {
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{
			"model": "test-model",
			"choices": []map[string]any{{
				"message": map[string]string{"role": "assistant", "content": `{"category":"billing","priority":"high"}`},
			}},
			"usage": map[string]int{"prompt_tokens": 10, "completion_tokens": 5},
		})
	}))
	defer provider.Close()
	var received struct {
		Authorization string
		Payload       evalRunPayload
	}
	receiver := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/api/v1/ai/eval-runs" {
			t.Fatalf("unexpected persist request: %s %s", r.Method, r.URL.Path)
		}
		received.Authorization = r.Header.Get("Authorization")
		if err := json.NewDecoder(r.Body).Decode(&received.Payload); err != nil {
			t.Fatalf("decode persist payload: %v", err)
		}
		w.WriteHeader(http.StatusCreated)
		json.NewEncoder(w).Encode(map[string]any{"id": "eval-1"})
	}))
	defer receiver.Close()

	dir := t.TempDir()
	suitePath := filepath.Join(dir, "suite.json")
	if err := os.WriteFile(suitePath, []byte(`{
		"name": "ticket",
		"capability": "text.classify",
		"cases": [{"id": "c1", "input": "invoice is wrong", "jsonKeys": ["category", "priority"]}]
	}`), 0o644); err != nil {
		t.Fatalf("write suite: %v", err)
	}
	failed, err := run([]string{
		"-suite", suitePath, "-base-url", provider.URL, "-model", "test-model",
		"-version", "v1.1", "-server", receiver.URL, "-token", "ops-secret",
		"-input-price", "2", "-output-price", "4",
	})
	if err != nil || failed {
		t.Fatalf("run: failed=%v err=%v", failed, err)
	}
	if received.Authorization != "Bearer ops-secret" {
		t.Fatalf("authorization = %q", received.Authorization)
	}
	payload := received.Payload
	if payload.Suite != "ticket" || payload.Capability != "text.classify" || payload.Version != "v1.1" ||
		payload.Provider != "eval" || payload.Model != "test-model" || payload.Total != 1 || payload.Passed != 1 ||
		payload.Failed != 0 || payload.InputTokens != 10 || payload.OutputTokens != 5 || payload.CostMicroUSD != 40 {
		t.Fatalf("unexpected payload: %+v", payload)
	}
	var report struct {
		AvgLatencyMS int64 `json:"avgLatencyMs"`
		CostMicroUSD int64 `json:"costMicroUsd"`
		Results      []struct {
			InputTokens  int `json:"inputTokens"`
			OutputTokens int `json:"outputTokens"`
		} `json:"results"`
	}
	if err := json.Unmarshal(payload.Report, &report); err != nil {
		t.Fatalf("decode nested report: %v", err)
	}
	if report.CostMicroUSD != 40 || len(report.Results) != 1 || report.Results[0].InputTokens != 10 || report.Results[0].OutputTokens != 5 {
		t.Fatalf("unexpected nested report: %+v", report)
	}
}

func TestRunRejectsNegativePriceAndPersistFailure(t *testing.T) {
	if _, err := run([]string{"-suite", "x", "-base-url", "http://example.invalid", "-model", "m", "-input-price", "-1"}); err == nil {
		t.Fatal("expected negative input price to be rejected")
	}
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{{"message": map[string]string{"role": "assistant", "content": "ok"}}},
		})
	}))
	defer provider.Close()
	receiver := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		w.Write([]byte(`{"error":"operations_forbidden"}`))
	}))
	defer receiver.Close()
	dir := t.TempDir()
	suitePath := filepath.Join(dir, "suite.json")
	if err := os.WriteFile(suitePath, []byte(`{"name":"s","capability":"c","cases":[{"id":"c1","input":"x"}]}`), 0o644); err != nil {
		t.Fatalf("write suite: %v", err)
	}
	if _, err := run([]string{"-suite", suitePath, "-base-url", provider.URL, "-model", "m", "-server", receiver.URL}); err == nil {
		t.Fatal("expected persist failure to surface")
	}
}
