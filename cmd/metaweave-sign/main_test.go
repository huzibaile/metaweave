package main

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"

	domain "github.com/huzibaile/metaweave/internal/domain/metadata"
)

func TestRunSignsManifest(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}
	manifest := domain.Manifest{
		APIVersion:  domain.ManifestAPIVersion,
		Kind:        domain.ManifestKind,
		Namespace:   "crm",
		Name:        "CRM",
		PackageKind: domain.PackageKindIndustry,
		Version:     "0.1.0",
	}
	raw, err := json.Marshal(&manifest)
	if err != nil {
		t.Fatalf("marshal manifest: %v", err)
	}
	var out bytes.Buffer
	if err := run([]string{
		"-key-id", "release-2026",
		"-private-key", base64.StdEncoding.EncodeToString(priv),
	}, strings.NewReader(string(raw)), &out); err != nil {
		t.Fatalf("run: %v", err)
	}
	var signed domain.Manifest
	if err := json.Unmarshal(out.Bytes(), &signed); err != nil {
		t.Fatalf("decode signed manifest: %v", err)
	}
	if signed.Signature == nil || signed.Signature.KeyID != "release-2026" || signed.Signature.Algorithm != "ed25519" {
		t.Fatalf("unexpected signature: %+v", signed.Signature)
	}
	payload, err := signed.CanonicalBytes()
	if err != nil {
		t.Fatalf("canonical bytes: %v", err)
	}
	signature, err := base64.StdEncoding.DecodeString(signed.Signature.Value)
	if err != nil {
		t.Fatalf("decode signature: %v", err)
	}
	if !ed25519.Verify(pub, payload, signature) {
		t.Fatalf("signature does not verify")
	}
}

func TestRunRejectsMissingKey(t *testing.T) {
	var out bytes.Buffer
	if err := run(nil, strings.NewReader("{}"), &out); err == nil {
		t.Fatalf("expected error for missing flags")
	}
}
