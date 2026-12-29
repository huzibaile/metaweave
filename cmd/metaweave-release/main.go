// Command metaweave-release 是 MetaWeave 发布流水线的统一入口：
// 构建不可变制品、漏洞扫描、Ed25519 签名/校验、环境提升、回退、撤回与状态查询。
// 它只管理服务端二进制发行包，与 DEF-046 的元数据包仓库无关。
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/huzibaile/metaweave/internal/platform/release"
)

const usageText = `metaweave-release - 可验证的 MetaWeave 发布与提升工具

用法:
  metaweave-release build   [--version X.Y.Z] [--out DIR] [--platforms linux/amd64,linux/arm64|current] [--allow-dirty] [--root DIR]
  metaweave-release scan    [--root DIR] [--target ./...] [--allow-unavailable] [--report FILE]
  metaweave-release keygen  --out DIR
  metaweave-release sign    (--artifact DIR | --version V [--out DIR]) --key PRIVATE_KEY
  metaweave-release verify  (--artifact DIR | --version V [--out DIR]) (--public-key FILE | --keyring DIR) [--json]
  metaweave-release promote --env test|staging|prod --version V --operator ID [--reason TEXT] (--public-key FILE | --keyring DIR)
  metaweave-release rollback --env test|staging|prod --to V --operator ID --reason TEXT (--public-key FILE | --keyring DIR)
  metaweave-release yank    --version V --operator ID --reason TEXT
  metaweave-release status  [--json]

通用参数与约定:
  --out DIR        发布仓库目录；默认 $RELEASE_STORE 或 ./.tmp/releases（已被 .gitignore 忽略）
  --public-key     受信 Ed25519 公钥 PEM；默认 $RELEASE_PUBLIC_KEY
  --keyring        受信公钥目录（*.pub.pem）；默认 $RELEASE_KEYRING
  --chain          环境晋级链；默认 $RELEASE_ENV_CHAIN 或 test,staging,prod（禁止跳级）
  --operator       操作者身份；默认 $RELEASE_OPERATOR
  build 默认构建 linux/amd64 与 linux/arm64；--platforms current 仅用于本机验收
  build 的版本也可来自 $VERSION；漏洞扫描不可用时默认拒绝，仅开发环境可显式设置 ALLOW_SCAN_UNAVAILABLE=1
  私钥文件权限必须为 0600，且不得位于仓库内；公钥通过独立渠道分发，不随制品目录发布
`

func main() {
	if err := run(os.Args[1:], os.Stdout, os.Stderr); err != nil {
		fmt.Fprintf(os.Stderr, "metaweave-release: error: %v\n", err)
		os.Exit(1)
	}
}

func run(args []string, stdout, stderr io.Writer) error {
	if len(args) == 0 || args[0] == "-h" || args[0] == "--help" || args[0] == "help" {
		fmt.Fprint(stdout, usageText)
		return nil
	}
	command, rest := args[0], args[1:]
	switch command {
	case "build":
		return cmdBuild(rest, stdout, stderr)
	case "scan":
		return cmdScan(rest, stdout, stderr)
	case "keygen":
		return cmdKeygen(rest, stdout, stderr)
	case "sign":
		return cmdSign(rest, stdout, stderr)
	case "verify":
		return cmdVerify(rest, stdout, stderr)
	case "promote":
		return cmdPromote(rest, stdout, stderr)
	case "rollback":
		return cmdRollback(rest, stdout, stderr)
	case "yank":
		return cmdYank(rest, stdout, stderr)
	case "status":
		return cmdStatus(rest, stdout, stderr)
	default:
		return fmt.Errorf("unknown command %q (run metaweave-release help)", command)
	}
}

func newFlagSet(name string, stderr io.Writer) *flag.FlagSet {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(stderr)
	return fs
}

func parseFlags(fs *flag.FlagSet, args []string) error {
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("unexpected positional arguments: %s", strings.Join(fs.Args(), " "))
	}
	return nil
}

func envDefault(name, fallback string) string {
	if value, ok := os.LookupEnv(name); ok && strings.TrimSpace(value) != "" {
		return value
	}
	return fallback
}

func writeJSON(w io.Writer, value any) error {
	data, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(w, "%s\n", data)
	return err
}

func openStore(out string) (*release.Store, error) {
	return release.NewStore(out)
}

func cmdBuild(args []string, stdout, stderr io.Writer) error {
	fs := newFlagSet("build", stderr)
	version := fs.String("version", envDefault("VERSION", ""), "release version (semver, no leading v)")
	out := fs.String("out", envDefault("RELEASE_STORE", ""), "release store directory")
	platforms := fs.String("platforms", envDefault("RELEASE_PLATFORMS", release.DefaultPlatformSpec), "comma-separated GOOS/GOARCH list or 'current'")
	allowDirty := fs.Bool("allow-dirty", os.Getenv("RELEASE_ALLOW_DIRTY") == "1", "allow building from a dirty git tree (non-promotable to staging/prod)")
	root := fs.String("root", envDefault("RELEASE_ROOT", "."), "repository root")
	if err := parseFlags(fs, args); err != nil {
		return err
	}
	rootDir := *root
	if strings.TrimSpace(*out) == "" {
		*out = release.DefaultStoreDir(rootDir)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
	defer cancel()
	result, err := release.Build(ctx, release.BuildOptions{
		Root:       *root,
		StoreDir:   *out,
		Version:    *version,
		Platforms:  *platforms,
		AllowDirty: *allowDirty,
		Log:        stderr,
	})
	if err != nil {
		return err
	}
	fmt.Fprintf(stdout, "artifact=%s\nversion=%s\nscan=%s\n", result.ArtifactDir, result.Version, result.Manifest.Scan.Status)
	return nil
}

func cmdScan(args []string, stdout, stderr io.Writer) error {
	fs := newFlagSet("scan", stderr)
	root := fs.String("root", envDefault("RELEASE_ROOT", "."), "repository root")
	target := fs.String("target", "./...", "go package pattern passed to govulncheck")
	allow := fs.Bool("allow-unavailable", os.Getenv("ALLOW_SCAN_UNAVAILABLE") == "1", "development only: emit skipped report if scanner is unavailable")
	report := fs.String("report", "", "write scan report JSON to this file")
	if err := parseFlags(fs, args); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Minute)
	defer cancel()
	result, err := release.RunScan(ctx, release.ScanOptions{
		Root:             *root,
		Target:           *target,
		AllowUnavailable: *allow,
	})
	if result != nil {
		data, marshalErr := json.MarshalIndent(result, "", "  ")
		if marshalErr != nil {
			return marshalErr
		}
		if *report != "" {
			if writeErr := os.WriteFile(*report, append(data, '\n'), 0o644); writeErr != nil {
				return fmt.Errorf("write scan report: %w", writeErr)
			}
		}
		fmt.Fprintf(stdout, "scan.status=%s tool=%s version=%s findings=%d\n", result.Status, result.Tool, result.ToolVersion, result.FindingsCount)
		if result.Reason != "" {
			fmt.Fprintf(stdout, "scan.reason=%s\n", result.Reason)
		}
		for _, finding := range result.Findings {
			fmt.Fprintf(stdout, "finding: %s %s %s\n", finding.OSV, finding.Package, finding.Function)
		}
	}
	return err
}

func cmdKeygen(args []string, stdout, stderr io.Writer) error {
	fs := newFlagSet("keygen", stderr)
	out := fs.String("out", "", "private key output directory (outside the repository)")
	if err := parseFlags(fs, args); err != nil {
		return err
	}
	if strings.TrimSpace(*out) == "" {
		return fmt.Errorf("--out DIR is required (generate keys outside the repository)")
	}
	root := envDefault("RELEASE_ROOT", ".")
	keys, err := release.GenerateKeyPair(*out, root)
	if err != nil {
		return err
	}
	fmt.Fprintf(stdout, "keyId=%s\nprivateKey=%s\npublicKey=%s\n", keys.KeyID, keys.PrivateKeyPath, keys.PublicKeyPath)
	fmt.Fprintln(stderr, "metaweave-release: keep the private key in a 0600 file or, preferably, a KMS; distribute only the public key")
	return nil
}

func resolveSigningKey(flagValue string) (string, error) {
	key := flagValue
	if key == "" {
		key = envDefault("RELEASE_SIGNING_KEY", "")
	}
	if key == "" {
		return "", fmt.Errorf("signing key is required (--key or RELEASE_SIGNING_KEY)")
	}
	return key, nil
}

func cmdSign(args []string, stdout, stderr io.Writer) error {
	fs := newFlagSet("sign", stderr)
	artifact := fs.String("artifact", "", "artifact directory to sign")
	version := fs.String("version", "", "version in the release store (alternative to --artifact)")
	out := fs.String("out", "", "release store directory")
	key := fs.String("key", "", "Ed25519 private key PEM (0600); defaults to $RELEASE_SIGNING_KEY")
	if err := parseFlags(fs, args); err != nil {
		return err
	}
	keyPath, err := resolveSigningKey(*key)
	if err != nil {
		return err
	}
	var sig *release.Signature
	var dir string
	switch {
	case *artifact != "" && *version != "":
		return fmt.Errorf("use either --artifact or --version, not both")
	case *artifact != "":
		dir = *artifact
		sig, err = release.SignArtifact(dir, keyPath, envDefault("RELEASE_ROOT", "."))
	case *version != "":
		storeDir := *out
		if storeDir == "" {
			storeDir = envDefault("RELEASE_STORE", release.DefaultStoreDir("."))
		}
		store, storeErr := openStore(storeDir)
		if storeErr != nil {
			return storeErr
		}
		dir = store.ArtifactDir(*version)
		sig, err = release.SignStoredArtifact(store, *version, keyPath, envDefault("RELEASE_ROOT", "."))
	default:
		return fmt.Errorf("--artifact DIR or --version VERSION (with optional --out) is required")
	}
	if err != nil {
		return err
	}
	fmt.Fprintf(stdout, "signed=%s\nkeyId=%s\ndigest=%s\nsignature=%s\n", dir, sig.KeyID, sig.Digest, filepath.Join(dir, release.SignatureFileName))
	return nil
}

func cmdVerify(args []string, stdout, stderr io.Writer) error {
	fs := newFlagSet("verify", stderr)
	artifact := fs.String("artifact", "", "artifact directory to verify")
	version := fs.String("version", "", "version in the release store (alternative to --artifact)")
	out := fs.String("out", "", "release store directory")
	publicKey := fs.String("public-key", envDefault("RELEASE_PUBLIC_KEY", ""), "trusted Ed25519 public key PEM")
	keyring := fs.String("keyring", envDefault("RELEASE_KEYRING", ""), "trusted public key directory")
	asJSON := fs.Bool("json", false, "print result as JSON")
	if err := parseFlags(fs, args); err != nil {
		return err
	}
	var dir string
	switch {
	case *artifact != "" && *version != "":
		return fmt.Errorf("use either --artifact or --version, not both")
	case *artifact != "":
		dir = *artifact
	case *version != "":
		storeDir := *out
		if storeDir == "" {
			storeDir = envDefault("RELEASE_STORE", release.DefaultStoreDir("."))
		}
		store, err := openStore(storeDir)
		if err != nil {
			return err
		}
		normalized, err := release.NormalizeVersion(*version)
		if err != nil {
			return err
		}
		dir = store.ArtifactDir(normalized)
	default:
		return fmt.Errorf("--artifact DIR or --version VERSION (with optional --out) is required")
	}
	result, err := release.VerifyArtifact(dir, release.VerifyOptions{PublicKeyFile: *publicKey, KeyringDir: *keyring})
	if err != nil {
		return err
	}
	if *asJSON {
		return writeJSON(stdout, result)
	}
	fmt.Fprintf(stdout, "verify=ok\nartifact=%s\nversion=%s\ndigest=%s\nkeyId=%s\nscan=%s\n", dir, result.Manifest.Version, result.Digest, result.KeyID, result.Manifest.Scan.Status)
	return nil
}

func cmdPromote(args []string, stdout, stderr io.Writer) error {
	fs := newFlagSet("promote", stderr)
	env := fs.String("env", "", "target environment: test|staging|prod")
	version := fs.String("version", "", "version to promote")
	out := fs.String("out", envDefault("RELEASE_STORE", ""), "release store directory")
	operator := fs.String("operator", envDefault("RELEASE_OPERATOR", ""), "operator identity")
	reason := fs.String("reason", "", "optional promotion reason")
	chain := fs.String("chain", envDefault("RELEASE_ENV_CHAIN", ""), "environment promotion chain")
	publicKey := fs.String("public-key", envDefault("RELEASE_PUBLIC_KEY", ""), "trusted Ed25519 public key PEM")
	keyring := fs.String("keyring", envDefault("RELEASE_KEYRING", ""), "trusted public key directory")
	asJSON := fs.Bool("json", false, "print result as JSON")
	if err := parseFlags(fs, args); err != nil {
		return err
	}
	if strings.TrimSpace(*out) == "" {
		*out = envDefault("RELEASE_STORE", release.DefaultStoreDir("."))
	}
	store, err := openStore(*out)
	if err != nil {
		return err
	}
	parsedChain, err := release.ParseChain(*chain)
	if err != nil {
		return err
	}
	result, err := release.Promote(release.PromoteOptions{
		Store:    store,
		Env:      *env,
		Version:  *version,
		Operator: *operator,
		Reason:   *reason,
		Chain:    parsedChain,
		Trust:    release.VerifyOptions{PublicKeyFile: *publicKey, KeyringDir: *keyring},
	})
	if err != nil {
		return err
	}
	return printPromotionResult(stdout, "promote", result, *asJSON)
}

func cmdRollback(args []string, stdout, stderr io.Writer) error {
	fs := newFlagSet("rollback", stderr)
	env := fs.String("env", "", "target environment: test|staging|prod")
	to := fs.String("to", "", "previously promoted version to restore")
	out := fs.String("out", envDefault("RELEASE_STORE", ""), "release store directory")
	operator := fs.String("operator", envDefault("RELEASE_OPERATOR", ""), "operator identity")
	reason := fs.String("reason", "", "rollback reason (required)")
	chain := fs.String("chain", envDefault("RELEASE_ENV_CHAIN", ""), "environment promotion chain")
	publicKey := fs.String("public-key", envDefault("RELEASE_PUBLIC_KEY", ""), "trusted Ed25519 public key PEM")
	keyring := fs.String("keyring", envDefault("RELEASE_KEYRING", ""), "trusted public key directory")
	asJSON := fs.Bool("json", false, "print result as JSON")
	if err := parseFlags(fs, args); err != nil {
		return err
	}
	if strings.TrimSpace(*out) == "" {
		*out = envDefault("RELEASE_STORE", release.DefaultStoreDir("."))
	}
	store, err := openStore(*out)
	if err != nil {
		return err
	}
	parsedChain, err := release.ParseChain(*chain)
	if err != nil {
		return err
	}
	result, err := release.Rollback(release.RollbackOptions{
		Store:     store,
		Env:       *env,
		ToVersion: *to,
		Operator:  *operator,
		Reason:    *reason,
		Chain:     parsedChain,
		Trust:     release.VerifyOptions{PublicKeyFile: *publicKey, KeyringDir: *keyring},
	})
	if err != nil {
		return err
	}
	return printPromotionResult(stdout, "rollback", result, *asJSON)
}

func printPromotionResult(stdout io.Writer, command string, result *release.PromoteResult, asJSON bool) error {
	if asJSON {
		return writeJSON(stdout, result)
	}
	state := "changed"
	if !result.Changed {
		state = "unchanged-idempotent"
	}
	fmt.Fprintf(stdout, "%s=%s environment=%s version=%s previous=%s digest=%s signatureKeyId=%s scan=%s\n", command, state, result.Environment, result.Version, result.PreviousVersion, result.ArtifactDigest, result.SignatureKeyID, result.ScanStatus)
	return nil
}

func cmdYank(args []string, stdout, stderr io.Writer) error {
	fs := newFlagSet("yank", stderr)
	version := fs.String("version", "", "version to yank")
	out := fs.String("out", envDefault("RELEASE_STORE", ""), "release store directory")
	operator := fs.String("operator", envDefault("RELEASE_OPERATOR", ""), "operator identity")
	reason := fs.String("reason", "", "yank reason (required)")
	if err := parseFlags(fs, args); err != nil {
		return err
	}
	if strings.TrimSpace(*out) == "" {
		*out = envDefault("RELEASE_STORE", release.DefaultStoreDir("."))
	}
	store, err := openStore(*out)
	if err != nil {
		return err
	}
	if err := release.Yank(release.YankOptions{Store: store, Version: *version, Operator: *operator, Reason: *reason}); err != nil {
		return err
	}
	normalized, _ := release.NormalizeVersion(*version)
	fmt.Fprintf(stdout, "yank=ok version=%s environmentCountsUnchanged=true\n", normalized)
	return nil
}

func cmdStatus(args []string, stdout, stderr io.Writer) error {
	fs := newFlagSet("status", stderr)
	out := fs.String("out", envDefault("RELEASE_STORE", ""), "release store directory")
	chain := fs.String("chain", envDefault("RELEASE_ENV_CHAIN", ""), "environment chain to report")
	asJSON := fs.Bool("json", false, "print status as JSON")
	if err := parseFlags(fs, args); err != nil {
		return err
	}
	if strings.TrimSpace(*out) == "" {
		*out = envDefault("RELEASE_STORE", release.DefaultStoreDir("."))
	}
	store, err := openStore(*out)
	if err != nil {
		return err
	}
	parsedChain, err := release.ParseChain(*chain)
	if err != nil {
		return err
	}
	report, err := release.Status(store, parsedChain)
	if err != nil {
		return err
	}
	if *asJSON {
		return writeJSON(stdout, report)
	}
	for _, env := range report.Environments {
		current := env.CurrentVersion
		if current == "" {
			current = "<none>"
		}
		fmt.Fprintf(stdout, "environment=%s current=%s digest=%s updatedAt=%s\n", env.Environment, current, env.CurrentDigest, env.UpdatedAt)
		for _, record := range env.History {
			fmt.Fprintf(stdout, "  #%d %s version=%s previous=%s digest=%s keyId=%s scan=%s operator=%s at=%s reason=%s\n", record.Sequence, record.Action, record.Version, record.PreviousVersion, record.ArtifactDigest, record.SignatureKeyID, record.ScanStatus, record.Operator, record.At, record.Reason)
		}
	}
	for _, yanked := range report.Yanked {
		fmt.Fprintf(stdout, "yanked version=%s operator=%s at=%s reason=%s\n", yanked.Version, yanked.Operator, yanked.At, yanked.Reason)
	}
	return nil
}
