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
