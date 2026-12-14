// Command metaweave-sbom 生成 CycloneDX 1.5 SBOM。
package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/huzibaile/metaweave/internal/platform/sbom"
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "metaweave-sbom:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	flags := flag.NewFlagSet("metaweave-sbom", flag.ContinueOnError)
	out := flags.String("o", "dist/sbom.cdx.json", "output path")
	dir := flags.String("dir", ".", "module directory")
	version := flags.String("version", "dev", "tool version recorded in metadata")
	if err := flags.Parse(args); err != nil {
		return err
	}
	sum, err := os.Open(filepath.Join(*dir, "go.sum"))
	if err != nil {
		return fmt.Errorf("open go.sum: %w", err)
	}
	defer sum.Close()
	modules, err := sbom.ParseGoSum(sum)
	if err != nil {
		return err
	}
	mainModule, err := readMainModule(filepath.Join(*dir, "go.mod"))
	if err != nil {
		return err
	}
	modules = append(modules, sbom.Module{Path: mainModule, Main: true})
	document, err := sbom.Generate(modules, "metaweave-sbom", *version)
	if err != nil {
		return err
	}
	document = append(document, '\n')
	if err := os.MkdirAll(filepath.Dir(*out), 0o755); err != nil {
		return err
	}
	return os.WriteFile(*out, document, 0o644)
}

// readMainModule 读取 go.mod 的 module 声明。
func readMainModule(path string) (string, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("open go.mod: %w", err)
	}
	for _, line := range strings.Split(string(raw), "\n") {
		fields := strings.Fields(line)
		if len(fields) == 2 && fields[0] == "module" {
			return fields[1], nil
		}
	}
	return "", fmt.Errorf("go.mod has no module directive")
}
