package release

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

// VerifyOptions 指定显式受信锚点；两者至少提供一个。
type VerifyOptions struct {
	PublicKeyFile string
	KeyringDir    string
}

// VerifyResult 是签名与制品完整性校验成功的结果。
type VerifyResult struct {
	ArtifactDir string
	Manifest    Manifest
	Digest      string
	KeyID       string
	Signature   Signature
}

// artifactInspection 是不依赖受信公钥的制品结构与摘要检查结果。
type artifactInspection struct {
	Dir             string
	Manifest        Manifest
	ManifestBytes   []byte
	SBOMBytes       []byte
	ChecksumsBytes  []byte
	ScanReportBytes []byte
	Digest          [32]byte
}

var checksumLinePattern = regexp.MustCompile(`^([0-9a-f]{64})  ([A-Za-z0-9._+-]+)$`)

// sha256Hex 返回字节串的 SHA-256 小写十六进制摘要。
func sha256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// computeReleaseDigest 对清单、SBOM、SHA256SUMS 三个文件的原始字节做域分隔规范摘要。
func computeReleaseDigest(manifestBytes, sbomBytes, checksumsBytes []byte) [32]byte {
	h := sha256.New()
	h.Write([]byte(digestDomain + "\n"))
	h.Write([]byte("manifest:" + sha256Hex(manifestBytes) + "\n"))
	h.Write([]byte("sbom:" + sha256Hex(sbomBytes) + "\n"))
	h.Write([]byte("checksums:" + sha256Hex(checksumsBytes) + "\n"))
	var out [32]byte
	copy(out[:], h.Sum(nil))
	return out
}

// sha256File 流式计算文件摘要和大小，不把大二进制整体读入内存。
func sha256File(path string) (string, int64, error) {
	file, err := os.Open(path)
	if err != nil {
		return "", 0, err
	}
	defer file.Close()
	h := sha256.New()
	info, err := file.Stat()
	if err != nil {
		return "", 0, err
	}
	if !info.Mode().IsRegular() {
		return "", 0, fmt.Errorf("%s is not a regular file", path)
	}
	n, err := io.Copy(h, file)
	if err != nil {
		return "", 0, err
	}
	return hex.EncodeToString(h.Sum(nil)), n, nil
}

// parseChecksums 严格解析 sha256sum 文本格式；拒绝空行、注释、二进制标记、路径和重复项。
func parseChecksums(data []byte) (map[string]string, error) {
	if len(data) == 0 {
		return nil, fmt.Errorf("%s is empty", ChecksumsFileName)
	}
	if strings.ContainsRune(string(data), '\r') {
		return nil, fmt.Errorf("%s contains carriage returns", ChecksumsFileName)
	}
	text := string(data)
	if !strings.HasSuffix(text, "\n") {
		return nil, fmt.Errorf("%s must end with a newline", ChecksumsFileName)
	}
	lines := strings.Split(strings.TrimSuffix(text, "\n"), "\n")
	out := make(map[string]string, len(lines))
	for i, line := range lines {
		match := checksumLinePattern.FindStringSubmatch(line)
		if match == nil {
			return nil, fmt.Errorf("%s line %d is not \"<sha256>  <file>\"", ChecksumsFileName, i+1)
		}
		name := match[2]
		if _, exists := out[name]; exists {
			return nil, fmt.Errorf("%s line %d duplicates %s", ChecksumsFileName, i+1, name)
		}
		out[name] = match[1]
	}
	return out, nil
}

// formatChecksums 按文件名排序生成规范的 SHA256SUMS。
func formatChecksums(entries map[string]string) []byte {
	names := make([]string, 0, len(entries))
	for name := range entries {
		names = append(names, name)
	}
	sort.Strings(names)
	var b strings.Builder
	for _, name := range names {
		b.WriteString(entries[name])
		b.WriteString("  ")
		b.WriteString(name)
		b.WriteString("\n")
	}
	return []byte(b.String())
}

// validateManifest 校验清单的字段格式、允许的平台白名单、扫描状态与一致性约束。
func validateManifest(m *Manifest) error {
	if m.SchemaVersion != SchemaVersion {
		return fmt.Errorf("unsupported schemaVersion %d (expected %d)", m.SchemaVersion, SchemaVersion)
	}
	if m.Name != ReleaseName {
		return fmt.Errorf("unexpected artifact name %q", m.Name)
	}
	canonical, err := NormalizeVersion(m.Version)
	if err != nil {
		return err
	}
	if canonical != m.Version {
		return fmt.Errorf("version %q is not canonical (expected %q)", m.Version, canonical)
	}
	if !IsValidCommit(m.Commit) {
		return fmt.Errorf("commit %q is not a lowercase 40/64 character git hex object name", m.Commit)
	}
	if m.SourceDateEpoch < 0 || m.SourceDateEpoch > maxSourceDateEpoch {
		return fmt.Errorf("sourceDateEpoch %d is out of range", m.SourceDateEpoch)
	}
	parsedTime, err := time.Parse(time.RFC3339, m.BuildTime)
	if err != nil || parsedTime.UTC().Format(time.RFC3339) != m.BuildTime {
		return fmt.Errorf("buildTime %q is not a UTC RFC 3339 timestamp", m.BuildTime)
	}
	if want := time.Unix(m.SourceDateEpoch, 0).UTC().Format(time.RFC3339); m.BuildTime != want {
		return fmt.Errorf("buildTime %q does not match sourceDateEpoch (%s)", m.BuildTime, want)
	}
	if !strings.HasPrefix(m.GoVersion, "go") || len(m.GoVersion) < 3 {
		return fmt.Errorf("goVersion %q is invalid", m.GoVersion)
	}
	if len(m.Platforms) == 0 || len(m.Platforms) > len(supportedPlatforms) {
		return fmt.Errorf("manifest must contain between 1 and %d platforms", len(supportedPlatforms))
	}
	if m.SBOM.File != SBOMFileName {
		return fmt.Errorf("sbom.file must be %s", SBOMFileName)
	}
	if m.SBOM.Format != "CycloneDX" || m.SBOM.SpecVersion != "1.5" {
		return fmt.Errorf("sbom must be CycloneDX 1.5")
	}
	if !isLowerHex(m.SBOM.SHA256, 64) || m.SBOM.Size <= 0 {
		return fmt.Errorf("sbom sha256/size is invalid")
	}
	seen := make(map[string]bool)
	for _, p := range m.Platforms {
		platform, err := ParsePlatform(p.Platform)
		if err != nil {
			return fmt.Errorf("manifest platform: %w", err)
		}
		if platform.OS != p.OS || platform.Arch != p.Arch {
			return fmt.Errorf("platform %s os/arch fields are inconsistent", p.Platform)
		}
		if p.File != ArtifactFileName(m.Version, platform) {
			return fmt.Errorf("platform %s file %q does not match expected %q", p.Platform, p.File, ArtifactFileName(m.Version, platform))
		}
		if !isLowerHex(p.SHA256, 64) || p.Size <= 0 {
			return fmt.Errorf("platform %s sha256/size is invalid", p.Platform)
		}
		if p.SBOMDigest != m.SBOM.SHA256 {
			return fmt.Errorf("platform %s sbomDigest does not match sbom.sha256", p.Platform)
		}
		if seen[p.Platform] {
			return fmt.Errorf("duplicate platform %s", p.Platform)
		}
		seen[p.Platform] = true
	}
	if m.Checksums.File != ChecksumsFileName || !isLowerHex(m.Checksums.SHA256, 64) {
		return fmt.Errorf("checksums reference is invalid")
	}
	if m.Scan.ReportFile != ScanReportFileName || !isLowerHex(m.Scan.ReportSHA256, 64) {
		return fmt.Errorf("scan report reference is invalid")
	}
	if m.Scan.Tool == "" || m.Scan.ToolVersion == "" {
		return fmt.Errorf("scan tool/toolVersion must not be empty")
	}
	if m.Scan.FindingsCount < 0 {
		return fmt.Errorf("scan findingsCount must not be negative")
	}
	switch m.Scan.Status {
	case ScanStatusPassed:
		if m.Scan.FindingsCount != 0 || m.Scan.AllowUnavailable {
			return fmt.Errorf("passed scan must have zero findings and allowUnavailable=false")
		}
	case ScanStatusSkipped:
		if !m.Scan.AllowUnavailable || strings.TrimSpace(m.Scan.Reason) == "" || m.Scan.FindingsCount != 0 {
			return fmt.Errorf("skipped scan must be explicitly allowed, have a non-empty reason and zero findings")
		}
	default:
		return fmt.Errorf("manifest scan.status %q is not accepted (only passed or skipped)", m.Scan.Status)
	}
	return nil
}

// validateScanReport 校验扫描报告与清单、原始字节摘要一致。
func validateScanReport(m *Manifest, report *ScanReport, actualSHA string) error {
	if report.SchemaVersion != SchemaVersion {
		return fmt.Errorf("scan report schemaVersion %d is unsupported", report.SchemaVersion)
	}
	if report.Status != m.Scan.Status || report.Tool != m.Scan.Tool || report.ToolVersion != m.Scan.ToolVersion {
		return fmt.Errorf("scan report status/tool does not match manifest")
	}
	if report.AllowUnavailable != m.Scan.AllowUnavailable || report.Reason != m.Scan.Reason || report.Target == "" {
		return fmt.Errorf("scan report reason/allowUnavailable/target does not match manifest")
	}
	if report.FindingsCount != len(report.Findings) || report.FindingsCount != m.Scan.FindingsCount {
		return fmt.Errorf("scan report findingsCount does not match findings or manifest")
	}
	switch report.Status {
	case ScanStatusPassed:
		if report.FindingsCount != 0 || report.AllowUnavailable {
			return fmt.Errorf("passed scan report must have zero findings and allowUnavailable=false")
		}
	case ScanStatusSkipped:
		if !report.AllowUnavailable || strings.TrimSpace(report.Reason) == "" || report.FindingsCount != 0 {
			return fmt.Errorf("skipped scan report must be explicitly allowed with a reason and zero findings")
		}
	default:
		return fmt.Errorf("scan report status %q is not accepted", report.Status)
	}
	if actualSHA != m.Scan.ReportSHA256 {
		return fmt.Errorf("scan report digest does not match manifest")
	}
	return nil
}

// inspectArtifact 校验文件集合、SHA256SUMS、平台二进制、SBOM、扫描报告与规范摘要，
// 但不验证发布者签名；sign 与 verify 共用这一检查以避免规则漂移。
func inspectArtifact(dir string) (*artifactInspection, error) {
	if strings.TrimSpace(dir) == "" {
		return nil, fmt.Errorf("artifact directory is required")
	}
	info, err := os.Stat(dir)
	if err != nil {
		return nil, fmt.Errorf("stat artifact directory %s: %w", dir, err)
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("artifact path %s is not a directory", dir)
	}
	manifestPath := filepath.Join(dir, ManifestFileName)
	manifestBytes, err := os.ReadFile(manifestPath)
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", ManifestFileName, err)
	}
	var manifest Manifest
	if err := json.Unmarshal(manifestBytes, &manifest); err != nil {
		return nil, fmt.Errorf("parse %s: %w", ManifestFileName, err)
	}
	if err := validateManifest(&manifest); err != nil {
		return nil, fmt.Errorf("invalid %s: %w", ManifestFileName, err)
	}

	sbomBytes, err := os.ReadFile(filepath.Join(dir, SBOMFileName))
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", SBOMFileName, err)
	}
	if got := sha256Hex(sbomBytes); got != manifest.SBOM.SHA256 || int64(len(sbomBytes)) != manifest.SBOM.Size {
		return nil, fmt.Errorf("%s digest or size does not match manifest", SBOMFileName)
	}
	var bom struct {
		BOMFormat   string `json:"bomFormat"`
		SpecVersion string `json:"specVersion"`
	}
	if err := json.Unmarshal(sbomBytes, &bom); err != nil {
		return nil, fmt.Errorf("parse %s: %w", SBOMFileName, err)
	}
	if bom.BOMFormat != manifest.SBOM.Format || bom.SpecVersion != manifest.SBOM.SpecVersion {
		return nil, fmt.Errorf("%s format/specVersion does not match manifest", SBOMFileName)
	}

	checksumsBytes, err := os.ReadFile(filepath.Join(dir, ChecksumsFileName))
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", ChecksumsFileName, err)
	}
	if got := sha256Hex(checksumsBytes); got != manifest.Checksums.SHA256 {
		return nil, fmt.Errorf("%s digest does not match manifest", ChecksumsFileName)
	}
	sums, err := parseChecksums(checksumsBytes)
	if err != nil {
		return nil, err
	}
	expected := make(map[string]string, len(manifest.Platforms)+2)
	for _, p := range manifest.Platforms {
		expected[p.File] = p.SHA256
	}
	expected[SBOMFileName] = manifest.SBOM.SHA256
	expected[ScanReportFileName] = manifest.Scan.ReportSHA256
	if len(sums) != len(expected) {
		return nil, fmt.Errorf("%s has %d entries; expected %d", ChecksumsFileName, len(sums), len(expected))
	}
	for name, want := range expected {
		got, ok := sums[name]
		if !ok {
			return nil, fmt.Errorf("%s is missing an entry for %s", ChecksumsFileName, name)
		}
		if got != want {
			return nil, fmt.Errorf("%s entry for %s does not match manifest", ChecksumsFileName, name)
		}
	}

	scanBytes, err := os.ReadFile(filepath.Join(dir, ScanReportFileName))
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", ScanReportFileName, err)
	}
	var report ScanReport
	if err := json.Unmarshal(scanBytes, &report); err != nil {
		return nil, fmt.Errorf("parse %s: %w", ScanReportFileName, err)
	}
	if err := validateScanReport(&manifest, &report, sha256Hex(scanBytes)); err != nil {
		return nil, fmt.Errorf("invalid %s: %w", ScanReportFileName, err)
	}

	allowed := map[string]bool{
		ManifestFileName:   true,
		SignatureFileName:  true,
		SBOMFileName:       true,
		ChecksumsFileName:  true,
		ScanReportFileName: true,
	}
	platformByFile := make(map[string]PlatformArtifact, len(manifest.Platforms))
	for _, p := range manifest.Platforms {
		allowed[p.File] = true
		platformByFile[p.File] = p
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, fmt.Errorf("list artifact directory %s: %w", dir, err)
	}
	seenFiles := make(map[string]bool, len(entries))
	for _, entry := range entries {
		name := entry.Name()
		if !allowed[name] {
			return nil, fmt.Errorf("unexpected entry %q in artifact directory", name)
		}
		full := filepath.Join(dir, name)
		li, err := os.Lstat(full)
		if err != nil {
			return nil, fmt.Errorf("stat artifact entry %s: %w", name, err)
		}
		if !li.Mode().IsRegular() {
			return nil, fmt.Errorf("artifact entry %q is not a regular file", name)
		}
		seenFiles[name] = true
		if name == ManifestFileName || name == ChecksumsFileName || name == SignatureFileName {
			continue
		}
		if name == SBOMFileName || name == ScanReportFileName {
			continue
		}
		p, ok := platformByFile[name]
		if !ok {
			return nil, fmt.Errorf("unexpected artifact file %q", name)
		}
		digest, size, err := sha256File(full)
		if err != nil {
			return nil, fmt.Errorf("hash artifact %s: %w", name, err)
		}
		if digest != p.SHA256 || size != p.Size {
			return nil, fmt.Errorf("artifact %s digest or size does not match manifest", name)
		}
	}
	for name := range allowed {
		if !seenFiles[name] {
			if name == SignatureFileName {
				continue
			}
			return nil, fmt.Errorf("missing required artifact file %s", name)
		}
	}

	inspection := &artifactInspection{
		Dir:             dir,
		Manifest:        manifest,
		ManifestBytes:   manifestBytes,
		SBOMBytes:       sbomBytes,
		ChecksumsBytes:  checksumsBytes,
		ScanReportBytes: scanBytes,
		Digest:          computeReleaseDigest(manifestBytes, sbomBytes, checksumsBytes),
	}
	return inspection, nil
}

// SignArtifact 为已通过结构校验的制品目录写入分离签名 release-signature.json。
// 已存在的签名绝不覆盖；repoRoot 非空时拒绝使用位于仓库工作树内的私钥。
func SignArtifact(dir, keyFile, repoRoot string) (*Signature, error) {
	if strings.TrimSpace(keyFile) == "" {
		return nil, fmt.Errorf("signing key path is required")
	}
	if strings.TrimSpace(repoRoot) != "" {
		inside, err := pathWithin(keyFile, repoRoot)
		if err != nil {
			return nil, fmt.Errorf("resolve signing key path: %w", err)
		}
		if inside {
			return nil, fmt.Errorf("refusing to use a signing key inside repository %s; keep release keys outside the repository", repoRoot)
		}
	}
	signaturePath := filepath.Join(dir, SignatureFileName)
	if _, err := os.Lstat(signaturePath); err == nil {
		return nil, fmt.Errorf("%s already exists in %s; refusing to overwrite an existing signature", SignatureFileName, dir)
	} else if !os.IsNotExist(err) {
		return nil, fmt.Errorf("check existing signature: %w", err)
	}
	inspection, err := inspectArtifact(dir)
	if err != nil {
		return nil, err
	}
	priv, keyID, err := LoadPrivateKey(keyFile)
	if err != nil {
		return nil, err
	}
	sig := Signature{
		SchemaVersion: SchemaVersion,
		Algorithm:     SignatureAlgorithm,
		KeyID:         keyID,
		Digest:        hex.EncodeToString(inspection.Digest[:]),
		Signature:     base64.StdEncoding.EncodeToString(ed25519.Sign(priv, inspection.Digest[:])),
	}
	data, err := marshalJSONIndent(&sig)
	if err != nil {
		return nil, fmt.Errorf("encode signature: %w", err)
	}
	if err := atomicWriteFile(signaturePath, data, 0o444); err != nil {
		return nil, fmt.Errorf("write %s: %w", SignatureFileName, err)
	}
	return &sig, nil
}

// SignStoredArtifact 在发布仓库锁内为指定版本目录签名。
func SignStoredArtifact(store *Store, version, keyFile, repoRoot string) (*Signature, error) {
	if store == nil {
		return nil, fmt.Errorf("release store is required")
	}
	canonical, err := NormalizeVersion(version)
	if err != nil {
		return nil, err
	}
	unlock, err := store.Lock()
	if err != nil {
		return nil, err
	}
	defer unlock()
	return SignArtifact(store.ArtifactDir(canonical), keyFile, repoRoot)
}

// signedPayload 校验签名文档字段并返回待验证的原始摘要与签名字节。
func (sig *Signature) signedPayload(computedDigest [32]byte) ([]byte, error) {
	if sig.SchemaVersion != SchemaVersion {
		return nil, fmt.Errorf("unsupported signature schemaVersion %d", sig.SchemaVersion)
	}
	if sig.Algorithm != SignatureAlgorithm {
		return nil, fmt.Errorf("unsupported signature algorithm %q", sig.Algorithm)
	}
	if !isLowerHex(sig.KeyID, 16) {
		return nil, fmt.Errorf("signature keyId is not 16 lowercase hex characters")
	}
	if !isLowerHex(sig.Digest, 64) {
		return nil, fmt.Errorf("signature digest is not a lowercase SHA-256 hex string")
	}
	if sig.Digest != hex.EncodeToString(computedDigest[:]) {
		return nil, fmt.Errorf("release digest mismatch: signature covers a different manifest/SBOM/checksums")
	}
	raw, err := base64.StdEncoding.DecodeString(sig.Signature)
	if err != nil {
		return nil, fmt.Errorf("signature is not valid base64: %w", err)
	}
	if len(raw) != ed25519.SignatureSize {
		return nil, fmt.Errorf("signature has %d bytes; expected %d", len(raw), ed25519.SignatureSize)
	}
	return raw, nil
}

// VerifyArtifact 校验完整制品并验证签名。必须显式提供受信公钥和/或 keyring。
// 缺签名、未知平台、额外或缺失文件、任意字节篡改、错误公钥都会失败。
func VerifyArtifact(dir string, opts VerifyOptions) (*VerifyResult, error) {
	keys, err := LoadTrustedKeys(opts.PublicKeyFile, opts.KeyringDir)
	if err != nil {
		return nil, err
	}
	inspection, err := inspectArtifact(dir)
	if err != nil {
		return nil, err
	}
	sigPath := filepath.Join(dir, SignatureFileName)
	rawSig, err := os.ReadFile(sigPath)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, fmt.Errorf("missing %s; refusing to trust an unsigned artifact", SignatureFileName)
		}
		return nil, fmt.Errorf("read %s: %w", SignatureFileName, err)
	}
	var sig Signature
	if err := json.Unmarshal(rawSig, &sig); err != nil {
		return nil, fmt.Errorf("parse %s: %w", SignatureFileName, err)
	}
	sigBytes, err := sig.signedPayload(inspection.Digest)
	if err != nil {
		return nil, err
	}
	var trusted *TrustedKey
	known := make([]string, 0, len(keys))
	for i := range keys {
		known = append(known, keys[i].KeyID)
		if keys[i].KeyID == sig.KeyID {
			trusted = &keys[i]
		}
	}
	if trusted == nil {
		return nil, fmt.Errorf("signature keyId %s is not trusted (trusted keyIds: %s)", sig.KeyID, strings.Join(known, ", "))
	}
	if !ed25519.Verify(trusted.PublicKey, inspection.Digest[:], sigBytes) {
		return nil, fmt.Errorf("Ed25519 signature verification failed for keyId %s", sig.KeyID)
	}
	return &VerifyResult{
		ArtifactDir: dir,
		Manifest:    inspection.Manifest,
		Digest:      hex.EncodeToString(inspection.Digest[:]),
		KeyID:       sig.KeyID,
		Signature:   sig,
	}, nil
}
