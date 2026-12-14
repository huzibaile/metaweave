package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestCheckFindsBrokenRelativeLinks(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "README.md"), []byte("[ok](docs/a.md)\n[bad](docs/missing.md)\n[web](https://example.com)\n[anchor](#top)\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "docs"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "docs", "a.md"), []byte("# a\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	broken, err := check(root)
	if err != nil {
		t.Fatalf("check: %v", err)
	}
	if len(broken) != 1 || broken[0] != "README.md: docs/missing.md" {
		t.Fatalf("unexpected broken links: %v", broken)
	}
}

func TestCleanTarget(t *testing.T) {
	cases := map[string]string{
		"docs/a.md#section":   "docs/a.md",
		"<docs/a.md>":         "docs/a.md",
		"docs/a.md \"title\"": "docs/a.md",
		"docs/%E4%B8%AD.md":   "docs/中.md",
	}
	for input, want := range cases {
		if got := cleanTarget(input); got != want {
			t.Fatalf("cleanTarget(%q) = %q, want %q", input, got, want)
		}
	}
}
