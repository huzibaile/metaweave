package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

type pingFunc func(context.Context) error

func (function pingFunc) Ping(ctx context.Context) error {
	return function(ctx)
}

func TestHealthDoesNotDependOnDatabase(t *testing.T) {
	handler := NewHandler(pingFunc(func(context.Context) error {
		return errors.New("database is down")
	}), Services{})
	response := performRequest(handler, http.MethodGet, "/healthz")
	assertResponse(t, response, http.StatusOK, "ok", "")
}

func TestReadiness(t *testing.T) {
	tests := []struct {
		name       string
		database   Pinger
		wantStatus int
		wantState  string
		wantError  string
	}{
		{
			name: "ready",
			database: pingFunc(func(context.Context) error {
				return nil
			}),
			wantStatus: http.StatusOK,
			wantState:  "ready",
		},
		{
			name: "database failure is hidden",
			database: pingFunc(func(context.Context) error {
				return errors.New("secret host and SQL")
			}),
			wantStatus: http.StatusServiceUnavailable,
			wantState:  "not_ready",
			wantError:  "database_unavailable",
		},
		{
			name:       "missing database",
			database:   nil,
			wantStatus: http.StatusServiceUnavailable,
			wantState:  "not_ready",
			wantError:  "database_unavailable",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			response := performRequest(NewHandler(test.database, Services{}), http.MethodGet, "/readyz")
			assertResponse(t, response, test.wantStatus, test.wantState, test.wantError)
			if strings.Contains(response.Body.String(), "secret host") {
				t.Fatal("internal database error leaked")
			}
		})
	}
}

func TestReadinessHasTimeout(t *testing.T) {
	database := pingFunc(func(ctx context.Context) error {
		<-ctx.Done()
		return ctx.Err()
	})
	handler := newHandler(database, Services{}, 20*time.Millisecond)
	started := time.Now()
	response := performRequest(handler, http.MethodGet, "/readyz")
	if time.Since(started) > time.Second {
		t.Fatal("readiness timeout was not applied")
	}
	assertResponse(t, response, http.StatusServiceUnavailable, "not_ready", "database_unavailable")
}

func TestMethodNotAllowed(t *testing.T) {
	response := performRequest(NewHandler(nil, Services{}), http.MethodPost, "/healthz")
	if response.Code != http.StatusMethodNotAllowed {
		t.Fatalf("expected 405, got %d", response.Code)
	}
}

func performRequest(handler http.Handler, method, path string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(method, path, nil)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	return response
}

func assertResponse(t *testing.T, response *httptest.ResponseRecorder, status int, state, errorCode string) {
	t.Helper()
	if response.Code != status {
		t.Fatalf("expected status %d, got %d", status, response.Code)
	}
	if got := response.Header().Get("Content-Type"); got != "application/json; charset=utf-8" {
		t.Fatalf("unexpected content type: %q", got)
	}
	if got := response.Header().Get("X-Content-Type-Options"); got != "nosniff" {
		t.Fatalf("unexpected nosniff header: %q", got)
	}
	var body statusResponse
	if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if body.Status != state || body.Error != errorCode {
		t.Fatalf("unexpected body: %+v", body)
	}
}
