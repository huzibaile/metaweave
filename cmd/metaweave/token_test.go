package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	domainaudit "github.com/huzibaile/metaweave/internal/domain/audit"
	"github.com/huzibaile/metaweave/internal/platform/auth"
	"github.com/huzibaile/metaweave/internal/platform/config"
)

// tokenTestConfig 返回一份最小可用的 JWT 模式配置。
func tokenTestConfig() config.Config {
	return config.Config{
		AuthMode:      "jwt",
		AuthJWTSecret: strings.Repeat("k", 32),
		AuthJWTIssuer: "metaweave",
		AuthAudience:  "metaweave-api,console",
		DatabaseURL:   "postgres://metaweave:metaweave@localhost:5432/metaweave",
	}
}

func TestRunTokenIssueProducesUsableToken(t *testing.T) {
	cfg := tokenTestConfig()
	original := tokenAuditWriter
	var recorded domainaudit.Record
	tokenAuditWriter = func(_ context.Context, databaseURL string, record domainaudit.Record) error {
		if databaseURL != cfg.DatabaseURL {
			t.Fatalf("audit writer received database URL %q, want %q", databaseURL, cfg.DatabaseURL)
		}
		recorded = record
		return nil
	}
	t.Cleanup(func() { tokenAuditWriter = original })

	var out bytes.Buffer
	if err := runToken([]string{"issue", "--subject", "user-1", "--kind", "service", "--ttl", "30m"}, cfg, &out); err != nil {
		t.Fatalf("runToken: %v", err)
	}
	if recorded.Action != "auth.token.issue" || recorded.ResourceID != "user-1" || recorded.ResourceKind != "mw_principal" {
		t.Fatalf("unexpected audit record: %+v", recorded)
	}
	if recorded.After["kind"] != "service" {
		t.Fatalf("audit record missing kind: %+v", recorded.After)
	}
	if recorded.ID == "" || recorded.Timestamp.IsZero() {
		t.Fatalf("audit record missing identity: %+v", recorded)
	}
	token := strings.TrimSpace(out.String())
	if token == "" || strings.ContainsAny(token, " \n") {
		t.Fatalf("expected a single-line token, got %q", out.String())
	}

	authenticator, err := auth.NewJWTAuthenticator(auth.JWTConfig{
		Secret:   []byte(cfg.AuthJWTSecret),
		Issuer:   cfg.AuthJWTIssuer,
		Audience: []string{"metaweave-api", "console"},
	})
	if err != nil {
		t.Fatalf("NewJWTAuthenticator: %v", err)
	}
	req := httptest.NewRequest("GET", "/api/v1/me", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	principal, err := authenticator.Authenticate(req)
	if err != nil {
		t.Fatalf("Authenticate: %v", err)
	}
	if principal.ID != "user-1" || principal.Kind != auth.KindService {
		t.Fatalf("unexpected principal: %+v", principal)
	}

	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		t.Fatalf("expected three JWT segments, got %d", len(parts))
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		t.Fatalf("decode payload: %v", err)
	}
	var claims struct {
		Subject string   `json:"sub"`
		Issuer  string   `json:"iss"`
		Kind    string   `json:"kind"`
		Exp     int64    `json:"exp"`
		Aud     []string `json:"aud"`
	}
	if err := json.Unmarshal(payload, &claims); err != nil {
		t.Fatalf("unmarshal payload: %v", err)
	}
	if claims.Subject != "user-1" || claims.Issuer != "metaweave" || claims.Kind != "service" {
		t.Fatalf("unexpected claims: %+v", claims)
	}
	if len(claims.Aud) != 2 || claims.Aud[0] != "metaweave-api" {
		t.Fatalf("audience did not come from config: %+v", claims.Aud)
	}
	expires := time.Unix(claims.Exp, 0)
	if delta := time.Until(expires); delta < 29*time.Minute || delta > 31*time.Minute {
		t.Fatalf("unexpected expiry delta: %v", delta)
	}
}

func TestRunTokenIssueRejectsInvalidInput(t *testing.T) {
	original := tokenAuditWriter
	tokenAuditWriter = func(context.Context, string, domainaudit.Record) error {
		t.Fatal("audit writer must not run for invalid input")
		return nil
	}
	t.Cleanup(func() { tokenAuditWriter = original })
	cases := []struct {
		name string
		args []string
		cfg  config.Config
	}{
		{name: "missing subcommand"},
		{name: "unknown subcommand", args: []string{"sign"}},
		{name: "missing subject", args: []string{"issue"}},
		{name: "bad kind", args: []string{"issue", "--subject", "u1", "--kind", "robot"}, cfg: tokenTestConfig()},
		{name: "non positive ttl", args: []string{"issue", "--subject", "u1", "--ttl", "0s"}, cfg: tokenTestConfig()},
		{name: "non jwt mode", args: []string{"issue", "--subject", "u1"}, cfg: config.Config{AuthMode: "header"}},
		{name: "unknown flag", args: []string{"issue", "--subject", "u1", "--nope"}, cfg: tokenTestConfig()},
		{name: "extra argument", args: []string{"issue", "--subject", "u1", "extra"}, cfg: tokenTestConfig()},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var out bytes.Buffer
			if err := runToken(tc.args, tc.cfg, &out); err == nil {
				t.Fatal("expected an error")
			}
			if out.Len() != 0 {
				t.Fatalf("expected no token output, got %q", out.String())
			}
		})
	}
}
