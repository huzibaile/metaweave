package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func probeLookup(values map[string]string) func(string) (string, bool) {
	return func(key string) (string, bool) {
		value, ok := values[key]
		return value, ok
	}
}

type probeHTTPRequest struct {
	Model         string
	Input         []string
	Authorization string
}

func newProbeFake(t *testing.T, handler func(w http.ResponseWriter, req probeHTTPRequest)) (*httptest.Server, *[]probeHTTPRequest) {
	t.Helper()
	var mu = make(chan struct{}, 1)
	mu <- struct{}{}
	var requests []probeHTTPRequest
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		<-mu
		defer func() { mu <- struct{}{} }()
		if r.URL.Path != "/v1/embeddings" || r.Method != http.MethodPost {
			http.NotFound(w, r)
			return
		}
		var body struct {
			Model string   `json:"model"`
			Input []string `json:"input"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&body); err != nil {
			http.Error(w, "bad request body", http.StatusBadRequest)
			return
		}
		req := probeHTTPRequest{Model: body.Model, Input: body.Input, Authorization: r.Header.Get("Authorization")}
		requests = append(requests, req)
		handler(w, req)
	}))
	t.Cleanup(server.Close)
	return server, &requests
}

func writeProbeVectors(w http.ResponseWriter, texts []string, dim int) {
	type item struct {
		Index     int       `json:"index"`
		Embedding []float32 `json:"embedding"`
	}
	data := make([]item, len(texts))
	for i := range texts {
		vector := make([]float32, dim)
		vector[0] = 1
		data[i] = item{Index: i, Embedding: vector}
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"data": data})
}

func decodeProbeOutput(t *testing.T, out []byte) probeResult {
	t.Helper()
	var result probeResult
	if err := json.Unmarshal(out, &result); err != nil {
		t.Fatalf("probe output is not valid JSON: %v\n%s", err, out)
	}
	return result
}

func TestRunNoProviderFailsWithExplanation(t *testing.T) {
	var stdout, stderr bytes.Buffer
	code := run(nil, probeLookup(map[string]string{}), &stdout, &stderr)
	if code != 1 {
		t.Fatalf("expected exit code 1 without provider, got %d (stdout=%s stderr=%s)", code, stdout.String(), stderr.String())
	}
	result := decodeProbeOutput(t, stdout.Bytes())
	if result.Status != "error" || !strings.Contains(result.Error, "no embedding provider configured") {
		t.Fatalf("expected explanatory error JSON, got %+v", result)
	}
	if result.Routed || result.Vectors != 0 {
		t.Fatalf("no provider should not report routed/vectors: %+v", result)
	}
}

func TestRunRouterProbeSuccessAndSensitiveClassRejection(t *testing.T) {
	const dim = 64
	var calls atomic.Int32
	server, requests := newProbeFake(t, func(w http.ResponseWriter, req probeHTTPRequest) {
		calls.Add(1)
		if req.Authorization != "Bearer probe-secret-key" || req.Model != "probe-model" {
			http.Error(w, "unexpected probe request", http.StatusUnauthorized)
			return
		}
		writeProbeVectors(w, req.Input, dim)
	})
	routes, err := json.Marshal([]map[string]any{{
		"name": "local", "provider": "ollama", "baseUrl": server.URL + "/v1", "apiKeyEnv": "METAWEAVE_PROBE_TEST_KEY",
		"model": "probe-model", "dim": dim, "timeout": "2s", "maxRetries": 0, "rpm": 0, "priority": 10, "enabled": true,
	}})
	if err != nil {
		t.Fatalf("marshal routes: %v", err)
	}
	lookup := probeLookup(map[string]string{
		"METAWEAVE_AI_EMBEDDING_ROUTES":             string(routes),
		"METAWEAVE_AI_EMBEDDING_DEFAULT_DATA_CLASS": "sensitive",
		"METAWEAVE_PROBE_TEST_KEY":                  "probe-secret-key",
	})
	var stdout, stderr bytes.Buffer
	code := run([]string{"-text", "hello probe"}, lookup, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("probe failed: code=%d stdout=%s stderr=%s", code, stdout.String(), stderr.String())
	}
	result := decodeProbeOutput(t, stdout.Bytes())
	if result.Status != "ok" || !result.Routed || result.DataClass != "sensitive" || result.Model != "probe-model" ||
		result.Dimension != dim || result.Inputs != 1 || result.Vectors != 1 || result.LatencyMs < 0 {
		t.Fatalf("unexpected probe result: %+v", result)
	}
	if strings.Contains(stdout.String(), "probe-secret-key") || strings.Contains(stdout.String(), "hello probe") {
		t.Fatalf("probe output must not contain API key or input text: %s", stdout.String())
	}
	if calls.Load() != 1 || len(*requests) != 1 || len((*requests)[0].Input) != 1 || (*requests)[0].Input[0] != "hello probe" {
		t.Fatalf("unexpected provider requests: calls=%d requests=%+v", calls.Load(), *requests)
	}

	// 未知分级在路由校验处即被拒绝，不能触发任何提供方请求。
	stdout.Reset()
	stderr.Reset()
	code = run([]string{"-data-class", "secret", "-text", "TOP-SECRET-PROBE-INPUT"}, lookup, &stdout, &stderr)
	if code != 1 {
		t.Fatalf("invalid data class should fail with exit 1, got %d", code)
	}
	result = decodeProbeOutput(t, stdout.Bytes())
	if result.Status != "error" || !result.Routed || !strings.Contains(result.Error, "invalid data class") {
		t.Fatalf("unexpected invalid class result: %+v", result)
	}
	if calls.Load() != 1 {
		t.Fatalf("invalid data class must not reach provider, calls=%d", calls.Load())
	}
	if strings.Contains(stdout.String(), "TOP-SECRET-PROBE-INPUT") || strings.Contains(stdout.String(), "probe-secret-key") {
		t.Fatalf("probe error leaked input/key: %s", stdout.String())
	}
}

func TestRunProviderErrorIsSanitized(t *testing.T) {
	server, _ := newProbeFake(t, func(w http.ResponseWriter, _ probeHTTPRequest) {
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = io.WriteString(w, `{"error":"upstream body sk-live-body-secret"}`)
	})
	routes, err := json.Marshal([]map[string]any{{
		"name": "local", "provider": "ollama", "baseUrl": server.URL + "/v1", "apiKey": "probe-hardcoded-key",
		"model": "probe-model", "dim": 64, "maxRetries": 0, "rpm": 0, "enabled": true,
	}})
	if err != nil {
		t.Fatalf("marshal routes: %v", err)
	}
	lookup := probeLookup(map[string]string{
		"METAWEAVE_AI_EMBEDDING_ROUTES":             string(routes),
		"METAWEAVE_AI_EMBEDDING_DEFAULT_DATA_CLASS": "internal",
	})
	var stdout, stderr bytes.Buffer
	code := run([]string{"-text", "TOP-SECRET-PROBE-INPUT"}, lookup, &stdout, &stderr)
	if code != 1 {
		t.Fatalf("expected probe failure exit 1, got %d (stdout=%s stderr=%s)", code, stdout.String(), stderr.String())
	}
	result := decodeProbeOutput(t, stdout.Bytes())
	if result.Status != "error" || !result.Routed || !strings.Contains(result.Error, "server_error") || !strings.Contains(result.Error, "status=500") {
		t.Fatalf("unexpected sanitized error result: %+v", result)
	}
	output := stdout.String()
	for _, secret := range []string{"sk-live-body-secret", "upstream body", "TOP-SECRET-PROBE-INPUT", "probe-hardcoded-key"} {
		if strings.Contains(output, secret) {
			t.Fatalf("probe output leaked %q: %s", secret, output)
		}
	}
}

func TestRunLegacyProviderProbeIsMarkedNotRouted(t *testing.T) {
	const dim = 64
	server, requests := newProbeFake(t, func(w http.ResponseWriter, req probeHTTPRequest) {
		if req.Authorization != "Bearer legacy-probe-key" || req.Model != "legacy-probe-model" {
			http.Error(w, "unexpected legacy request", http.StatusUnauthorized)
			return
		}
		writeProbeVectors(w, req.Input, dim)
	})
	env := map[string]string{
		"METAWEAVE_AI_EMBEDDING_PROVIDER": "openai",
		"METAWEAVE_AI_EMBEDDING_BASE_URL": server.URL + "/v1",
		"METAWEAVE_AI_EMBEDDING_API_KEY":  "legacy-probe-key",
		"METAWEAVE_AI_EMBEDDING_MODEL":    "legacy-probe-model",
		"METAWEAVE_AI_EMBEDDING_DIM":      fmt.Sprintf("%d", dim),
		"METAWEAVE_AI_EMBEDDING_TIMEOUT":  "5s",
	}
	lookup := probeLookup(env)
	var stdout, stderr bytes.Buffer
	code := run([]string{"-text", "legacy probe text"}, lookup, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("legacy probe failed: code=%d stdout=%s stderr=%s", code, stdout.String(), stderr.String())
	}
	result := decodeProbeOutput(t, stdout.Bytes())
	if result.Status != "ok" || result.Routed || result.Vectors != 1 || result.Dimension != dim || result.DataClass != "internal" {
		t.Fatalf("unexpected legacy probe result: %+v", result)
	}
	if !strings.Contains(result.Note, "legacy single-provider mode ignores dataClass") {
		t.Fatalf("legacy probe must clearly mark that dataClass is not routed: %+v", result)
	}
	if strings.Contains(stdout.String(), "legacy-probe-key") {
		t.Fatalf("legacy probe output leaked key: %s", stdout.String())
	}
	if len(*requests) != 1 || len((*requests)[0].Input) != 1 || (*requests)[0].Input[0] != "legacy probe text" {
		t.Fatalf("unexpected legacy provider requests: %+v", *requests)
	}

	// 旧客户端错误正文同样不能出现在探针输出里。
	errorServer, _ := newProbeFake(t, func(w http.ResponseWriter, _ probeHTTPRequest) {
		w.WriteHeader(http.StatusBadGateway)
		_, _ = io.WriteString(w, "legacy-upstream-secret-body")
	})
	env["METAWEAVE_AI_EMBEDDING_BASE_URL"] = errorServer.URL + "/v1"
	stdout.Reset()
	stderr.Reset()
	code = run(nil, lookup, &stdout, &stderr)
	if code != 1 {
		t.Fatalf("expected legacy error exit 1, got %d", code)
	}
	if strings.Contains(stdout.String(), "legacy-upstream-secret-body") || strings.Contains(stdout.String(), "legacy-probe-key") {
		t.Fatalf("legacy probe error leaked body/key: %s", stdout.String())
	}
	result = decodeProbeOutput(t, stdout.Bytes())
	if result.Status != "error" || !strings.Contains(result.Error, "HTTP status 502") {
		t.Fatalf("unexpected legacy error result: %+v", result)
	}
}

func TestRunFlagErrors(t *testing.T) {
	var stdout, stderr bytes.Buffer
	code := run([]string{"-timeout", "0s"}, probeLookup(map[string]string{}), &stdout, &stderr)
	if code != 2 {
		t.Fatalf("expected usage error exit 2 for zero timeout, got %d", code)
	}
	result := decodeProbeOutput(t, stdout.Bytes())
	if result.Status != "error" || !strings.Contains(result.Error, "timeout must be positive") {
		t.Fatalf("unexpected zero timeout result: %+v", result)
	}

	stdout.Reset()
	stderr.Reset()
	code = run([]string{"-not-a-flag"}, probeLookup(map[string]string{}), &stdout, &stderr)
	if code != 2 || !strings.Contains(stderr.String(), "not-a-flag") {
		t.Fatalf("expected usage error exit 2 for unknown flag, got code=%d stderr=%q", code, stderr.String())
	}
}

func TestResolverClassPrecedence(t *testing.T) {
	lookup := probeLookup(map[string]string{
		"METAWEAVE_DATA_CLASSIFICATION":             "public",
		"METAWEAVE_AI_EMBEDDING_DEFAULT_DATA_CLASS": "sensitive",
	})
	if got := resolveProbeClass("", lookup); got != "sensitive" {
		t.Fatalf("dedicated embedding default class should win, got %q", got)
	}
	if got := resolveProbeClass(" INTERNAL ", lookup); got != "internal" {
		t.Fatalf("explicit flag should win and normalize, got %q", got)
	}
	if got := resolveProbeClass("", probeLookup(map[string]string{"METAWEAVE_DATA_CLASSIFICATION": "public"})); got != "public" {
		t.Fatalf("global classification fallback should apply, got %q", got)
	}
	if got := resolveProbeClass("", probeLookup(map[string]string{})); got != "internal" {
		t.Fatalf("default probe class should be internal, got %q", got)
	}
}
