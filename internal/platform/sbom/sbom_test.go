package sbom

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

func TestParseAndGenerateDeterministicSBOM(t *testing.T) {
	stream := strings.Join([]string{
		`{"Path":"github.com/huzibaile/metaweave","Main":true}`,
		`{"Path":"example.com/z","Version":"v1.2.0"}`,
		`{"Path":"example.com/a","Version":"v0.3.0"}`,
		`{"Path":"example.com/a","Version":"v0.3.0"}`,
		`{"Path":"example.com/local","Replace":{"Path":"../local","Version":"v0.0.1"}}`,
	}, "\n")
	modules, err := ParseModules(strings.NewReader(stream))
	if err != nil {
		t.Fatalf("parse modules: %v", err)
	}
	first, err := Generate(modules, "metaweave-sbom", "test")
	if err != nil {
		t.Fatalf("generate: %v", err)
	}
	second, err := Generate(modules, "metaweave-sbom", "test")
	if err != nil {
		t.Fatalf("generate again: %v", err)
	}
	if !bytes.Equal(first, second) {
		t.Fatalf("SBOM is not deterministic")
	}
	var document BOM
	if err := json.Unmarshal(first, &document); err != nil {
		t.Fatalf("decode SBOM: %v", err)
	}
	if document.BOMFormat != "CycloneDX" || document.SpecVersion != "1.5" {
		t.Fatalf("unexpected document header: %+v", document)
	}
	if document.Metadata.Component == nil || document.Metadata.Component.Name != "github.com/huzibaile/metaweave" {
		t.Fatalf("missing main component: %+v", document.Metadata.Component)
	}
	if len(document.Components) != 3 {
		t.Fatalf("expected 3 components, got %d", len(document.Components))
	}
	names := []string{document.Components[0].Name, document.Components[1].Name, document.Components[2].Name}
	if names[0] != "example.com/a" || names[1] != "example.com/local" || names[2] != "example.com/z" {
		t.Fatalf("components are not sorted by name: %v", names)
	}
	if document.Components[1].Version != "v0.0.1" || document.Components[1].PURL != "pkg:golang/example.com/local@v0.0.1" {
		t.Fatalf("replace not applied: %+v", document.Components[1])
	}
}

func TestParseGoSum(t *testing.T) {
	sum := strings.Join([]string{
		"example.com/a v0.3.0 h1:abc",
		"example.com/a v0.3.0/go.mod h1:def",
		"example.com/z v1.2.0 h1:ghi",
		"example.com/z v1.2.0 h1:ghi",
	}, "\n")
	modules, err := ParseGoSum(strings.NewReader(sum))
	if err != nil {
		t.Fatalf("parse go.sum: %v", err)
	}
	if len(modules) != 2 || modules[0].Path != "example.com/a" || modules[1].Path != "example.com/z" {
		t.Fatalf("unexpected modules: %+v", modules)
	}
	if _, err := ParseGoSum(strings.NewReader("")); err == nil {
		t.Fatalf("expected error for empty go.sum")
	}
}

func TestParseModulesRejectsInvalidStream(t *testing.T) {
	if _, err := ParseModules(strings.NewReader(`{"Version":"v1.0.0"}`)); err == nil {
		t.Fatalf("expected empty path error")
	}
	if _, err := ParseModules(strings.NewReader(`not-json`)); err == nil {
		t.Fatalf("expected decode error")
	}
}
