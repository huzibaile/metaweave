package release

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/huzibaile/metaweave/internal/platform/sbom"
)

// BuildOptions 控制一次可复现发布构建。
type BuildOptions struct {
	Root       string
	StoreDir   string
	Version    string
	Platforms  string
	AllowDirty bool
	Log        io.Writer
}

// BuildResult 是成功发布（尚未签名）的制品信息。
type BuildResult struct {
	Version     string
	ArtifactDir string
	Manifest    Manifest
}

// logf 在提供输出器时写入进度；库调用方可以传 nil 保持安静。
func logf(w io.Writer, format string, args ...any) {
	if w == nil {
		return
	}
	_, _ = fmt.Fprintf(w, format, args...)
}

// Build 扫描源码、交叉编译、生成 SBOM 与清单并原子发布到不可变仓库。
// 任一平台编译、扫描或一致性检查失败都不会留下可提升的制品目录。
func Build(ctx context.Context, opts BuildOptions) (*BuildResult, error) {
	root := opts.Root
	if strings.TrimSpace(root) == "" {
		root = "."
	}
	root, err := filepath.Abs(root)
	if err != nil {
		return nil, fmt.Errorf("resolve repository root: %w", err)
	}
	version, err := NormalizeVersion(opts.Version)
	if err != nil {
		return nil, err
	}
	platforms, err := ParsePlatforms(opts.Platforms, runtime.GOOS, runtime.GOARCH)
	if err != nil {
		return nil, err
	}
	storeDir := opts.StoreDir
	if strings.TrimSpace(storeDir) == "" {
		storeDir = DefaultStoreDir(root)
	}
	store, err := NewStore(storeDir)
	if err != nil {
		return nil, err
	}
	finalDir := store.ArtifactDir(version)
	if _, err := os.Lstat(finalDir); err == nil {
		return nil, fmt.Errorf("artifact %s already exists in %s and is immutable; publish a new version instead", version, store.Dir)
	} else if !os.IsNotExist(err) {
		return nil, fmt.Errorf("check existing artifact: %w", err)
	}
	if _, err := os.Stat(filepath.Join(root, "go.mod")); err != nil {
		return nil, fmt.Errorf("repository root %s has no readable go.mod: %w", root, err)
	}
	if _, err := os.Stat(filepath.Join(root, "cmd", "metaweave")); err != nil {
		return nil, fmt.Errorf("repository root %s has no cmd/metaweave: %w", root, err)
	}

	commit, dirty, err := resolveSource(ctx, root, opts.AllowDirty)
	if err != nil {
		return nil, err
	}
	epoch, err := resolveBuildEpoch(ctx, root, commit, dirty)
	if err != nil {
		return nil, err
	}
	buildTime := time.Unix(epoch, 0).UTC().Format(time.RFC3339)
	goVersion, err := goEnvValue(root, "GOVERSION")
	if err != nil {
		return nil, fmt.Errorf("resolve Go toolchain version: %w", err)
	}
	goVersion = strings.TrimSpace(goVersion)
	if !strings.HasPrefix(goVersion, "go") || len(goVersion) < 3 {
		return nil, fmt.Errorf("unexpected Go toolchain version %q", goVersion)
	}
	logf(opts.Log, "build: version=%s commit=%s dirty=%v buildTime=%s platforms=%s\n", version, commit, dirty, buildTime, joinPlatformNames(platforms))

	if err := os.MkdirAll(store.ArtifactsDir(), 0o755); err != nil {
		return nil, fmt.Errorf("create artifacts directory: %w", err)
	}
	staging, err := os.MkdirTemp(store.ArtifactsDir(), ".staging-"+version+"-")
	if err != nil {
		return nil, fmt.Errorf("create staging directory: %w", err)
	}
	published := false
	defer func() {
		if !published {
			_ = os.RemoveAll(staging)
		}
	}()

	allowUnavailable := os.Getenv("ALLOW_SCAN_UNAVAILABLE") == "1"
	scanReport, scanErr := RunScan(ctx, ScanOptions{Root: root, Target: "./...", AllowUnavailable: allowUnavailable})
	if scanErr != nil {
		if scanReport != nil {
			if data, marshalErr := marshalJSONIndent(scanReport); marshalErr == nil {
				if reportPath, writeErr := store.WriteRejectedScanReport(version, data); writeErr == nil {
					logf(opts.Log, "scan rejected: status=%s reason=%s report=%s\n", scanReport.Status, scanReport.Reason, reportPath)
					return nil, fmt.Errorf("%w (diagnostic report: %s)", scanErr, reportPath)
				}
			}
		}
		return nil, scanErr
	}
	if scanReport == nil {
		return nil, fmt.Errorf("%w: scanner returned no report", ErrScanFailed)
	}
	scanReportBytes, err := marshalJSONIndent(scanReport)
	if err != nil {
		return nil, fmt.Errorf("encode scan report: %w", err)
	}
	if err := os.WriteFile(filepath.Join(staging, ScanReportFileName), scanReportBytes, 0o644); err != nil {
		return nil, fmt.Errorf("write scan report: %w", err)
	}
	scanSHA := sha256Hex(scanReportBytes)
	logf(opts.Log, "scan: status=%s tool=%s toolVersion=%s findings=%d\n", scanReport.Status, scanReport.Tool, scanReport.ToolVersion, scanReport.FindingsCount)

	platformArtifacts := make([]PlatformArtifact, 0, len(platforms))
	for _, p := range platforms {
		outPath := filepath.Join(staging, ArtifactFileName(version, p))
		args := []string{
			"build", "-trimpath", "-buildvcs=false", "-mod=readonly",
			"-ldflags", "-s -w -X main.version=" + version,
			"-o", outPath, "./cmd/metaweave",
		}
		command := exec.CommandContext(ctx, "go", args...)
		command.Dir = root
		command.Env = withEnv(os.Environ(), "CGO_ENABLED=0", "GOOS="+p.OS, "GOARCH="+p.Arch, "GOTOOLCHAIN=local")
		var output bytes.Buffer
		command.Stdout = &output
		command.Stderr = &output
		if err := command.Run(); err != nil {
			return nil, fmt.Errorf("go build %s: %w: %s", p, err, truncateString(strings.TrimSpace(output.String()), 2000))
		}
		digest, size, err := sha256File(outPath)
		if err != nil {
			return nil, fmt.Errorf("hash built artifact %s: %w", p, err)
		}
		if size <= 0 {
			return nil, fmt.Errorf("go build %s produced an empty binary", p)
		}
		platformArtifacts = append(platformArtifacts, PlatformArtifact{
			Platform: p.String(),
			OS:       p.OS,
			Arch:     p.Arch,
			File:     filepath.Base(outPath),
			SHA256:   digest,
			Size:     size,
		})
		logf(opts.Log, "built: platform=%s file=%s size=%d sha256=%s\n", p, filepath.Base(outPath), size, digest)
	}
	sort.Slice(platformArtifacts, func(i, j int) bool { return platformArtifacts[i].Platform < platformArtifacts[j].Platform })

	sbomBytes, err := generateSBOM(root, version)
	if err != nil {
		return nil, err
	}
	sbomSHA := sha256Hex(sbomBytes)
	sbomSize := int64(len(sbomBytes))
	if err := os.WriteFile(filepath.Join(staging, SBOMFileName), sbomBytes, 0o644); err != nil {
		return nil, fmt.Errorf("write SBOM: %w", err)
	}
	for i := range platformArtifacts {
		platformArtifacts[i].SBOMDigest = sbomSHA
	}

	sumEntries := make(map[string]string, len(platformArtifacts)+2)
	for _, p := range platformArtifacts {
		sumEntries[p.File] = p.SHA256
	}
	sumEntries[SBOMFileName] = sbomSHA
	sumEntries[ScanReportFileName] = scanSHA
	checksumsBytes := formatChecksums(sumEntries)
	checksumsSHA := sha256Hex(checksumsBytes)
	if err := os.WriteFile(filepath.Join(staging, ChecksumsFileName), checksumsBytes, 0o644); err != nil {
		return nil, fmt.Errorf("write checksums: %w", err)
	}

	manifest := Manifest{
		SchemaVersion:   SchemaVersion,
		Name:            ReleaseName,
		Version:         version,
		Commit:          commit,
		Dirty:           dirty,
		BuildTime:       buildTime,
		SourceDateEpoch: epoch,
		GoVersion:       goVersion,
		Platforms:       platformArtifacts,
		SBOM: SBOMRef{
			File:        SBOMFileName,
			Format:      "CycloneDX",
			SpecVersion: "1.5",
			SHA256:      sbomSHA,
			Size:        sbomSize,
		},
		Scan: ScanSummary{
			Status:           scanReport.Status,
			Tool:             scanReport.Tool,
			ToolVersion:      scanReport.ToolVersion,
			ReportFile:       ScanReportFileName,
			ReportSHA256:     scanSHA,
			FindingsCount:    scanReport.FindingsCount,
			Reason:           scanReport.Reason,
			AllowUnavailable: scanReport.AllowUnavailable,
		},
		Checksums: ChecksumsRef{File: ChecksumsFileName, SHA256: checksumsSHA},
	}
	manifestBytes, err := marshalJSONIndent(&manifest)
	if err != nil {
		return nil, fmt.Errorf("encode manifest: %w", err)
	}
	if err := os.WriteFile(filepath.Join(staging, ManifestFileName), manifestBytes, 0o644); err != nil {
		return nil, fmt.Errorf("write manifest: %w", err)
	}

	// 发布前把暂存文件改为只读并自检，确保对外可见的制品已通过全部结构与摘要检查。
	entries, err := os.ReadDir(staging)
	if err != nil {
		return nil, fmt.Errorf("list staged files: %w", err)
	}
	for _, entry := range entries {
		if entry.IsDir() {
			return nil, fmt.Errorf("unexpected directory %q in staged artifact", entry.Name())
		}
		if err := os.Chmod(filepath.Join(staging, entry.Name()), 0o444); err != nil {
			return nil, fmt.Errorf("set read-only mode on staged file %s: %w", entry.Name(), err)
		}
	}
	if err := os.Chmod(staging, 0o755); err != nil {
		return nil, fmt.Errorf("set staging directory mode: %w", err)
	}
	if _, err := inspectArtifact(staging); err != nil {
		return nil, fmt.Errorf("staged artifact failed self-check: %w", err)
	}

	unlock, err := store.Lock()
	if err != nil {
		return nil, err
	}
	defer unlock()
	if _, err := os.Lstat(finalDir); err == nil {
		return nil, fmt.Errorf("artifact %s already exists in %s and is immutable; publish a new version instead", version, store.Dir)
	} else if !os.IsNotExist(err) {
		return nil, fmt.Errorf("check target artifact directory: %w", err)
	}
	if err := os.Rename(staging, finalDir); err != nil {
		return nil, fmt.Errorf("publish artifact directory: %w", err)
	}
	syncDirBestEffort(store.ArtifactsDir())
	published = true
	logf(opts.Log, "published: version=%s dir=%s (unsigned; run sign then verify)\n", version, finalDir)
	return &BuildResult{Version: version, ArtifactDir: finalDir, Manifest: manifest}, nil
}

// resolveSource 解析并强制 git 洁净检查。GIT_COMMIT 可覆盖清单记录的提交号，
// 但默认只有它等于 HEAD 且工作树无未提交文件时才允许构建。
func resolveSource(ctx context.Context, root string, allowDirty bool) (string, bool, error) {
	head, err := runGit(ctx, root, "rev-parse", "--verify", "HEAD")
	if err != nil {
		return "", false, fmt.Errorf("resolve git HEAD (release builds require a git checkout): %w", err)
	}
	head = strings.ToLower(strings.TrimSpace(head))
	if !IsValidCommit(head) {
		return "", false, fmt.Errorf("unexpected git HEAD %q", head)
	}
	commit := head
	if override := strings.TrimSpace(os.Getenv("GIT_COMMIT")); override != "" {
		override = strings.ToLower(override)
		if !IsValidCommit(override) {
			return "", false, fmt.Errorf("invalid GIT_COMMIT %q: expected 40 or 64 hex characters", override)
		}
		commit = override
	}
	status, err := runGit(ctx, root, "status", "--porcelain", "--untracked-files=all")
	if err != nil {
		return "", false, err
	}
	dirty := commit != head || status != ""
	if dirty && !allowDirty {
		detail := status
		if detail == "" {
			detail = fmt.Sprintf("GIT_COMMIT %s does not match HEAD %s", commit, head)
		}
		lines := strings.Split(detail, "\n")
		if len(lines) > 5 {
			lines = append(lines[:5], "...")
		}
		return "", false, fmt.Errorf("source tree is dirty; commit or stash changes first (or pass --allow-dirty for a local-only build that cannot be promoted to staging/prod): %s", strings.Join(lines, "; "))
	}
	return commit, dirty, nil
}

// runGit 在指定目录运行 git 并返回去掉首尾空白的标准输出。
func runGit(ctx context.Context, root string, args ...string) (string, error) {
	command := exec.CommandContext(ctx, "git", append([]string{"-C", root}, args...)...)
	var stdout, stderr bytes.Buffer
	command.Stdout = &stdout
	command.Stderr = &stderr
	if err := command.Run(); err != nil {
		message := strings.TrimSpace(stderr.String())
		if message != "" {
			return "", fmt.Errorf("git %s: %w: %s", strings.Join(args, " "), err, message)
		}
		return "", fmt.Errorf("git %s: %w", strings.Join(args, " "), err)
	}
	return strings.TrimSpace(stdout.String()), nil
}

// resolveBuildEpoch 优先使用 SOURCE_DATE_EPOCH；未设置时洁净构建取提交者时间，保证可复现。
func resolveBuildEpoch(ctx context.Context, root, commit string, dirty bool) (int64, error) {
	if raw, ok := os.LookupEnv("SOURCE_DATE_EPOCH"); ok && strings.TrimSpace(raw) != "" {
		value, err := strconv.ParseInt(strings.TrimSpace(raw), 10, 64)
		if err != nil || value < 0 || value > maxSourceDateEpoch {
			return 0, fmt.Errorf("invalid SOURCE_DATE_EPOCH %q: expected non-negative unix seconds no greater than %d", raw, int64(maxSourceDateEpoch))
		}
		return value, nil
	}
	if !dirty {
		if out, err := runGit(ctx, root, "show", "-s", "--format=%ct", commit); err == nil {
			if value, err := strconv.ParseInt(strings.TrimSpace(out), 10, 64); err == nil && value >= 0 && value <= maxSourceDateEpoch {
				return value, nil
			}
		}
	}
	return time.Now().UTC().Unix(), nil
}

// generateSBOM 复用 internal/platform/sbom 生成确定性 CycloneDX 1.5 文档。
func generateSBOM(root, version string) ([]byte, error) {
	sumPath := filepath.Join(root, "go.sum")
	sumFile, err := os.Open(sumPath)
	if err != nil {
		return nil, fmt.Errorf("open go.sum for SBOM: %w", err)
	}
	defer sumFile.Close()
	modules, err := sbom.ParseGoSum(sumFile)
	if err != nil {
		return nil, fmt.Errorf("parse go.sum for SBOM: %w", err)
	}
	rawMod, err := os.ReadFile(filepath.Join(root, "go.mod"))
	if err != nil {
		return nil, fmt.Errorf("read go.mod for SBOM: %w", err)
	}
	mainModule := parseMainModulePath(rawMod)
	if mainModule == "" {
		return nil, fmt.Errorf("go.mod has no module directive")
	}
	modules = append(modules, sbom.Module{Path: mainModule, Main: true})
	document, err := sbom.Generate(modules, "metaweave-sbom", version)
	if err != nil {
		return nil, fmt.Errorf("generate SBOM: %w", err)
	}
	if len(document) == 0 || document[len(document)-1] != '\n' {
		document = append(document, '\n')
	}
	return document, nil
}

// parseMainModulePath 从 go.mod 的 module 指令读取主模块路径。
func parseMainModulePath(raw []byte) string {
	for _, line := range strings.Split(string(raw), "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "module ") {
			path := strings.TrimSpace(strings.TrimPrefix(line, "module "))
			if i := strings.Index(path, "//"); i >= 0 {
				path = strings.TrimSpace(path[:i])
			}
			return strings.Trim(path, `"`)
		}
	}
	return ""
}

// joinPlatformNames 返回逗号分隔的平台列表用于日志。
func joinPlatformNames(platforms []Platform) string {
	names := make([]string, 0, len(platforms))
	for _, p := range platforms {
		names = append(names, p.String())
	}
	return strings.Join(names, ",")
}

// truncateString 限制日志中的子进程输出长度。
func truncateString(s string, limit int) string {
	if len(s) <= limit {
		return s
	}
	return s[:limit] + "...(truncated)"
}
