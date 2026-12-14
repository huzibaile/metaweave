// Command metaweave-sign 为包清单写入 Ed25519 签名（ADR-043）。
package main

import (
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"

	domain "github.com/huzibaile/metaweave/internal/domain/metadata"
)

func main() {
	if err := run(os.Args[1:], os.Stdin, os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "metaweave-sign:", err)
		os.Exit(1)
	}
}

func run(args []string, stdin io.Reader, stdout io.Writer) error {
	flags := flag.NewFlagSet("metaweave-sign", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	keyID := flags.String("key-id", "", "trusted key id configured on the installer")
	privateKey := flags.String("private-key", "", "base64 ed25519 private key (64 bytes) or seed (32 bytes)")
	in := flags.String("in", "-", "input manifest path, - for stdin")
	out := flags.String("out", "-", "output manifest path, - for stdout")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if *keyID == "" || *privateKey == "" {
		return fmt.Errorf("both -key-id and -private-key are required")
	}
	priv, err := parsePrivateKey(*privateKey)
	if err != nil {
		return err
	}
	raw, err := readInput(*in, stdin)
	if err != nil {
		return err
	}
	var manifest domain.Manifest
	if err := json.Unmarshal(raw, &manifest); err != nil {
		return fmt.Errorf("parse manifest: %w", err)
	}
	if err := manifest.Validate(); err != nil {
		return fmt.Errorf("validate manifest: %w", err)
	}
	if err := manifest.Sign(*keyID, priv); err != nil {
		return err
	}
	encoded, err := json.MarshalIndent(&manifest, "", "  ")
	if err != nil {
		return err
	}
	encoded = append(encoded, '\n')
	return writeOutput(*out, stdout, encoded)
}

func parsePrivateKey(value string) (ed25519.PrivateKey, error) {
	raw, err := base64.StdEncoding.DecodeString(value)
	if err != nil {
		return nil, fmt.Errorf("private key must be standard base64: %w", err)
	}
	switch len(raw) {
	case ed25519.PrivateKeySize:
		return ed25519.PrivateKey(raw), nil
	case ed25519.SeedSize:
		return ed25519.NewKeyFromSeed(raw), nil
	default:
		return nil, fmt.Errorf("private key must be 64 bytes or a 32-byte seed")
	}
}

func readInput(path string, stdin io.Reader) ([]byte, error) {
	if path == "-" {
		return io.ReadAll(stdin)
	}
	return os.ReadFile(path)
}

func writeOutput(path string, stdout io.Writer, data []byte) error {
	if path == "-" {
		_, err := stdout.Write(data)
		return err
	}
	return os.WriteFile(path, data, 0o600)
}
