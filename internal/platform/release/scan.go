package release

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// DefaultGovulncheckVersion 是默认固定的扫描工具版本。
const DefaultGovulncheckVersion = "v1.1.4"

// 扫描门禁的哨兵错误，调用方可用 errors.Is 区分失败原因。
var (
	// ErrScanUnavailable 表示找不到扫描器或缓存中缺少工具模块。
	ErrScanUnavailable = errors.New("vulnerability scanner unavailable")
	// ErrScanFindings 表示扫描器报告了漏洞。
	ErrScanFindings = errors.New("vulnerability findings reported")
	// ErrScanFailed 表示扫描器执行失败或输出不可解析。
	ErrScanFailed = errors.New("vulnerability scan failed")
)

// ScanOptions 控制一次源码级漏洞扫描。
type ScanOptions struct {
	Root             string
	Target           string
	AllowUnavailable bool
	Timeout          time.Duration
	Now              func() time.Time
}

// scannerCommand 描述已发现的 govulncheck 调用方式和初始版本标签。
type scannerCommand struct {
	argv               []string
	extraEnv           []string
	initialToolVersion string
}

// RunScan 发现并运行 govulncheck -json。默认 fail-closed：
// 不可用、执行出错、输出不可解析或存在任何 finding 都返回错误。
// 仅当 AllowUnavailable 显式为真且扫描器不可用时返回 skipped 报告。
func RunScan(ctx context.Context, opts ScanOptions) (*ScanReport, error) {
	root := opts.Root
	if strings.TrimSpace(root) == "" {
		root = "."
	}
	target := opts.Target
	if strings.TrimSpace(target) == "" {
		target = "./..."
	}
	now := opts.Now
	if now == nil {
		now = time.Now
	}
	started := now().UTC()
	report := &ScanReport{
		SchemaVersion: SchemaVersion,
		Status:        ScanStatusFailed,
		Tool:          "govulncheck",
		ToolVersion:   requestedGovulncheckVersion(),
		Mode:          "source",
		Target:        target,
		Findings:      []ScanFinding{},
		StartedAt:     started.Format(time.RFC3339),
	}
	finish := func() {
		finished := now().UTC()
		report.FinishedAt = finished.Format(time.RFC3339)
		report.DurationMs = finished.Sub(started).Milliseconds()
		if report.DurationMs < 0 {
			report.DurationMs = 0
		}
	}

	discovered, unavailableReason := discoverScanner(root, target)
	if discovered == nil {
		report.Reason = unavailableReason
		finish()
		if opts.AllowUnavailable {
			report.Status = ScanStatusSkipped
			report.AllowUnavailable = true
			return report, nil
		}
		report.Status = ScanStatusUnavailable
		return report, fmt.Errorf("%w: %s", ErrScanUnavailable, unavailableReason)
	}
	report.ToolVersion = discovered.initialToolVersion

	timeout := opts.Timeout
	if timeout <= 0 {
		if raw := strings.TrimSpace(os.Getenv("RELEASE_SCAN_TIMEOUT")); raw != "" {
			parsed, err := time.ParseDuration(raw)
			if err != nil || parsed <= 0 {
				report.Status = ScanStatusFailed
				report.Reason = fmt.Sprintf("invalid RELEASE_SCAN_TIMEOUT %q: expected a positive Go duration", raw)
				finish()
				return report, fmt.Errorf("%w: %s", ErrScanFailed, report.Reason)
			}
			timeout = parsed
		} else {
			timeout = 10 * time.Minute
		}
	}
	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(runCtx, discovered.argv[0], discovered.argv[1:]...)
	cmd.Dir = root
	cmd.Env = withEnv(os.Environ(), discovered.extraEnv...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	runErr := cmd.Run()
	finish()

	parsed, parseErr := parseGovulncheckJSON(stdout.Bytes())
	if parsed.Config.ScannerVersion != "" {
		report.ToolVersion = parsed.Config.ScannerVersion
	}
	if parsed.Config.ScannerName != "" {
		report.Tool = parsed.Config.ScannerName
	}
	if parsed.Config.ScanMode != "" {
		report.Mode = parsed.Config.ScanMode
	}
	switch {
	case parseErr != nil:
		report.Status = ScanStatusFailed
		report.Reason = fmt.Sprintf("invalid govulncheck JSON output: %v", parseErr)
		if runErr != nil {
			report.Reason += fmt.Sprintf("; command error: %v", runErr)
		}
		return report, fmt.Errorf("%w: %s", ErrScanFailed, report.Reason)
	case len(parsed.Findings) > 0:
		report.Status = ScanStatusFailed
		report.Findings = parsed.Findings
		report.FindingsCount = len(parsed.Findings)
		report.Reason = fmt.Sprintf("govulncheck reported %d finding(s)", len(parsed.Findings))
		return report, fmt.Errorf("%w: %s", ErrScanFindings, report.Reason)
	case runErr != nil:
		report.Status = ScanStatusFailed
		if runCtx.Err() == context.DeadlineExceeded || errors.Is(runCtx.Err(), context.DeadlineExceeded) {
			report.Reason = fmt.Sprintf("govulncheck timed out after %s", timeout)
		} else {
			report.Reason = fmt.Sprintf("govulncheck failed: %v", runErr)
		}
		if stderrText := strings.TrimSpace(stderr.String()); stderrText != "" && !strings.Contains(report.Reason, "timed out") {
			if len(stderrText) > 800 {
				stderrText = stderrText[:800] + "..."
			}
			report.Reason += ": " + stderrText
		}
		return report, fmt.Errorf("%w: %s", ErrScanFailed, report.Reason)
	case !parsed.SawJSON:
		report.Status = ScanStatusFailed
		report.Reason = "govulncheck produced no JSON output"
		return report, fmt.Errorf("%w: %s", ErrScanFailed, report.Reason)
	default:
		report.Status = ScanStatusPassed
		report.Findings = []ScanFinding{}
		report.FindingsCount = 0
		report.AllowUnavailable = false
		report.Reason = ""
		return report, nil
	}
}

// requestedGovulncheckVersion 读取 GOVULNCHECK_VERSION，缺省固定 v1.1.4。
func requestedGovulncheckVersion() string {
	version := strings.TrimSpace(os.Getenv("GOVULNCHECK_VERSION"))
	if version == "" {
		version = DefaultGovulncheckVersion
	}
	if !strings.HasPrefix(version, "v") {
		version = "v" + version
	}
	return version
}

// discoverScanner 依次尝试显式 GOVULNCHECK_BIN、PATH、以及已缓存的模块；
// 绝不触发网络下载，缓存缺失时返回清晰原因。
func discoverScanner(root, target string) (*scannerCommand, string) {
	version := requestedGovulncheckVersion()
	if !toolVersionPattern.MatchString(version) {
		return nil, fmt.Sprintf("invalid GOVULNCHECK_VERSION %q: expected a SemVer tag such as v1.1.4", version)
	}
	if override, ok := os.LookupEnv("GOVULNCHECK_BIN"); ok && strings.TrimSpace(override) != "" {
		path, err := exec.LookPath(strings.TrimSpace(override))
		if err != nil {
			return nil, fmt.Sprintf("GOVULNCHECK_BIN %q is not executable: %v", override, err)
		}
		return &scannerCommand{argv: []string{path, "-json", target}, initialToolVersion: "unknown"}, ""
	}
	if path, err := exec.LookPath("govulncheck"); err == nil {
		return &scannerCommand{argv: []string{path, "-json", target}, initialToolVersion: "unknown"}, ""
	}
	goBinary, err := exec.LookPath("go")
	if err != nil {
		return nil, fmt.Sprintf("govulncheck not found in PATH and go toolchain is unavailable: %v", err)
	}
	modcache, err := goEnvValue(root, "GOMODCACHE")
	if err != nil || strings.TrimSpace(modcache) == "" {
		return nil, fmt.Sprintf("govulncheck not found in PATH and GOMODCACHE could not be resolved: %v", err)
	}
	extracted := filepath.Join(modcache, "golang.org", "x", "vuln@"+version)
	zipPath := filepath.Join(modcache, "cache", "download", "golang.org", "x", "vuln", "@v", version+".zip")
	extractedInfo, extractedErr := os.Stat(extracted)
	zipInfo, zipErr := os.Stat(zipPath)
	if (extractedErr == nil && extractedInfo.IsDir()) || (zipErr == nil && zipInfo.Mode().IsRegular()) {
		// 离线运行 go run：禁止模块代理与校验和数据库网络访问，仅使用本地工具链。
		return &scannerCommand{
			argv:               []string{goBinary, "run", "golang.org/x/vuln/cmd/govulncheck@" + version, "-json", target},
			extraEnv:           []string{"GOPROXY=off", "GOSUMDB=off", "GOTOOLCHAIN=local"},
			initialToolVersion: version,
		}, ""
	}
	return nil, fmt.Sprintf("govulncheck not found in PATH and golang.org/x/vuln@%s is not present in GOMODCACHE (%s); refusing to download tools at release time (set GOVULNCHECK_BIN or pre-populate the module cache)", version, modcache)
}

// goEnvValue 在指定仓库目录运行 go env <name>，禁用工具链自动切换。
func goEnvValue(dir, name string) (string, error) {
	cmd := exec.Command("go", "env", name)
	cmd.Dir = dir
	cmd.Env = withEnv(os.Environ(), "GOTOOLCHAIN=local")
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg != "" {
			return "", fmt.Errorf("go env %s: %w: %s", name, err, msg)
		}
		return "", fmt.Errorf("go env %s: %w", name, err)
	}
	return strings.TrimSpace(stdout.String()), nil
}

// govulnConfig 是 govulncheck JSON 输出中的 config 消息。
type govulnConfig struct {
	ScannerName         string `json:"scanner_name"`
	ScannerNameCamel    string `json:"scannerName"`
	ScannerVersion      string `json:"scanner_version"`
	ScannerVersionCamel string `json:"scannerVersion"`
	ScanMode            string `json:"scan_mode"`
	ScanModeCamel       string `json:"scanMode"`
	ScanLevel           string `json:"scan_level"`
}

// govulnOSV 是 govulncheck JSON 输出中的 OSV 元数据消息。
type govulnOSV struct {
	ID      string   `json:"id"`
	Summary string   `json:"summary"`
	Aliases []string `json:"aliases"`
}

// govulnTraceEntry 是 finding 调用栈中的一帧。
type govulnTraceEntry struct {
	Module   string `json:"module"`
	Version  string `json:"version"`
	Package  string `json:"package"`
	Function string `json:"function"`
}

// govulnMessage 是 govulncheck 流式 JSON 的一个顶层对象。
type govulnMessage struct {
	Config  *govulnConfig `json:"config"`
	OSV     *govulnOSV    `json:"osv"`
	Finding *struct {
		OSV          string             `json:"osv"`
		FixedVersion string             `json:"fixed_version"`
		Trace        []govulnTraceEntry `json:"trace"`
	} `json:"finding"`
}

// parsedGovulncheck 是解析后的扫描结果与配置。
type parsedGovulncheck struct {
	Config   govulnConfig
	Findings []ScanFinding
	SawJSON  bool
}

// parseGovulncheckJSON 流式解析 govulncheck -json 输出，收集 finding 并用 OSV 元数据补全摘要。
func parseGovulncheckJSON(data []byte) (*parsedGovulncheck, error) {
	out := &parsedGovulncheck{Findings: []ScanFinding{}}
	osvMeta := make(map[string]*govulnOSV)
	decoder := json.NewDecoder(bytes.NewReader(data))
	messageCount := 0
	for {
		var msg govulnMessage
		err := decoder.Decode(&msg)
		if err == io.EOF {
			break
		}
		if err != nil {
			return out, fmt.Errorf("decode message %d: %w", messageCount+1, err)
		}
		messageCount++
		out.SawJSON = true
		if msg.Config != nil {
			if v := firstNonEmpty(msg.Config.ScannerName, msg.Config.ScannerNameCamel); v != "" {
				out.Config.ScannerName = v
			}
			if v := firstNonEmpty(msg.Config.ScannerVersion, msg.Config.ScannerVersionCamel); v != "" {
				out.Config.ScannerVersion = v
			}
			if v := firstNonEmpty(msg.Config.ScanMode, msg.Config.ScanModeCamel); v != "" {
				out.Config.ScanMode = v
			}
			if msg.Config.ScanLevel != "" {
				out.Config.ScanLevel = msg.Config.ScanLevel
			}
		}
		if msg.OSV != nil && msg.OSV.ID != "" {
			copyMeta := *msg.OSV
			osvMeta[msg.OSV.ID] = &copyMeta
		}
		if msg.Finding != nil {
			finding := ScanFinding{OSV: msg.Finding.OSV, FixedVersion: msg.Finding.FixedVersion}
			if finding.OSV == "" {
				finding.OSV = "unknown"
			}
			if len(msg.Finding.Trace) > 0 {
				top := msg.Finding.Trace[0]
				finding.Module = top.Module
				finding.Version = top.Version
				finding.Package = top.Package
				finding.Function = top.Function
			}
			out.Findings = append(out.Findings, finding)
		}
	}
	for i := range out.Findings {
		meta, ok := osvMeta[out.Findings[i].OSV]
		if !ok || meta == nil {
			continue
		}
		if out.Findings[i].Summary == "" {
			out.Findings[i].Summary = meta.Summary
		}
		if len(out.Findings[i].Aliases) == 0 && len(meta.Aliases) > 0 {
			out.Findings[i].Aliases = append([]string(nil), meta.Aliases...)
		}
	}
	return out, nil
}

// firstNonEmpty 返回第一个非空字符串。
func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if value != "" {
			return value
		}
	}
	return ""
}

// withEnv 复制环境变量并覆盖或追加给定的 KEY=VALUE。
func withEnv(base []string, overrides ...string) []string {
	if len(overrides) == 0 {
		return append([]string(nil), base...)
	}
	keys := make(map[string]bool, len(overrides))
	for _, kv := range overrides {
		if i := strings.IndexByte(kv, '='); i > 0 {
			keys[kv[:i]] = true
		}
	}
	out := make([]string, 0, len(base)+len(overrides))
	for _, kv := range base {
		if i := strings.IndexByte(kv, '='); i > 0 && keys[kv[:i]] {
			continue
		}
		out = append(out, kv)
	}
	return append(out, overrides...)
}
