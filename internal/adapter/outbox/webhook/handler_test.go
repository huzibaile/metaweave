package webhook

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	domain "github.com/huzibaile/metaweave/internal/domain/action"
)

func TestHandleSignsAndDeliversEnvelope(t *testing.T) {
	var got Envelope
	var body []byte
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			t.Errorf("method = %s", r.Method)
		}
		if r.Header.Get(HeaderEvent) != "document.created" {
			t.Errorf("event header = %q", r.Header.Get(HeaderEvent))
		}
		if r.Header.Get(HeaderEventID) != "evt-1" {
			t.Errorf("event id header = %q", r.Header.Get(HeaderEventID))
		}
		body, _ = io.ReadAll(r.Body)
		if err := json.Unmarshal(body, &got); err != nil {
			t.Errorf("decode body: %v", err)
		}
		timestamp := r.Header.Get(HeaderTimestamp)
		mac := hmac.New(sha256.New, []byte("secret"))
		mac.Write([]byte(timestamp + "." + string(body)))
		want := "v1=" + hex.EncodeToString(mac.Sum(nil))
		if r.Header.Get(HeaderSignature) != want {
			t.Errorf("signature = %q, want %q", r.Header.Get(HeaderSignature), want)
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()

	h := New(server.URL, "secret")
	event := domain.Event{ID: "evt-1", EventType: "document.created", AggregateType: "document", AggregateID: "doc-1", Payload: map[string]any{"title": "x"}, OccurredAt: time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)}
	if err := h.Handle(context.Background(), event); err != nil {
		t.Fatalf("handle: %v", err)
	}
	if got.ID != "evt-1" || got.AggregateID != "doc-1" || got.Payload["title"] != "x" {
		t.Fatalf("envelope = %+v", got)
	}
}

func TestHandleReturnsErrorOnNon2xx(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "boom", http.StatusInternalServerError)
	}))
	defer server.Close()

	err := New(server.URL, "secret").Handle(context.Background(), domain.Event{ID: "evt-2", EventType: "x"})
	if err == nil || !strings.Contains(err.Error(), "500") || !strings.Contains(err.Error(), "boom") {
		t.Fatalf("err = %v", err)
	}
}

func TestHandleHonorsTimeout(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(200 * time.Millisecond)
	}))
	defer server.Close()

	h := New(server.URL, "secret", WithTimeout(50*time.Millisecond))
	err := h.Handle(context.Background(), domain.Event{ID: "evt-3", EventType: "x"})
	if err == nil {
		t.Fatal("expected timeout error")
	}
}

func TestSignDeterministic(t *testing.T) {
	a := Sign([]byte("k"), "1", []byte("{}"))
	b := Sign([]byte("k"), "1", []byte("{}"))
	if a != b || !strings.HasPrefix(a, "v1=") {
		t.Fatalf("signatures = %q / %q", a, b)
	}
	if a == Sign([]byte("k"), "2", []byte("{}")) {
		t.Fatal("timestamp must be signed")
	}
}
