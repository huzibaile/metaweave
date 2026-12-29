package release

import (
	"fmt"
	"regexp"
	"sort"
	"strings"
)

// DefaultPlatformSpec 是生产构建默认的平台矩阵。
const DefaultPlatformSpec = "linux/amd64,linux/arm64"

// maxSourceDateEpoch 是 RFC 3339 可表示的最大 Unix 秒数（9999-12-31T23:59:59Z）。
const maxSourceDateEpoch = 253402300799

// Platform 描述一个构建目标。
type Platform struct {
	OS   string
	Arch string
}

// String 返回 os/arch 形式。
func (p Platform) String() string {
	return p.OS + "/" + p.Arch
}

// supportedPlatforms 是 release 仓库和校验器共同接受的平台白名单。
var supportedPlatforms = map[string]Platform{
	"linux/amd64":  {OS: "linux", Arch: "amd64"},
	"linux/arm64":  {OS: "linux", Arch: "arm64"},
	"darwin/amd64": {OS: "darwin", Arch: "amd64"},
	"darwin/arm64": {OS: "darwin", Arch: "arm64"},
}

var (
	// semverPattern 是 SemVer 2.0.0 的完整语法；不接受前导零、空标识符和 v 前缀。
	semverPattern = regexp.MustCompile(`^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)(?:-((?:0|[1-9][0-9]*|[0-9]*[A-Za-z-][0-9A-Za-z-]*)(?:\.(?:0|[1-9][0-9]*|[0-9]*[A-Za-z-][0-9A-Za-z-]*))*))?(?:\+([0-9A-Za-z-]+(?:\.[0-9A-Za-z-]+)*))?$`)
	// hexPattern 用于校验小写十六进制摘要与提交号。
	hexPattern = regexp.MustCompile(`^[0-9a-f]+$`)
	// toolVersionPattern 约束离线缓存探测所用的 govulncheck 版本字符串，防止路径穿越。
	toolVersionPattern = regexp.MustCompile(`^v[0-9]+\.[0-9]+\.[0-9]+(?:[-+][0-9A-Za-z.]+)?$`)
)

// NormalizeVersion 校验版本并去掉可选的单个 v 前缀；返回值是规范 SemVer 字符串。
func NormalizeVersion(raw string) (string, error) {
	s := strings.TrimSpace(raw)
	s = strings.TrimPrefix(s, "v")
	if len(s) > 128 || !semverPattern.MatchString(s) {
		return "", fmt.Errorf("invalid version %q: expected SemVer MAJOR.MINOR.PATCH[-prerelease][+build] with optional v prefix", raw)
	}
	return s, nil
}

// isLowerHex 判断 s 是否恰为 n 位小写十六进制字符。
func isLowerHex(s string, n int) bool {
	return len(s) == n && hexPattern.MatchString(s)
}

// IsValidCommit 判断 s 是否为 git 的 40 位 SHA-1 或 64 位 SHA-256 提交号（小写）。
func IsValidCommit(s string) bool {
	return isLowerHex(s, 40) || isLowerHex(s, 64)
}

// ParsePlatform 解析白名单中的 os/arch。
func ParsePlatform(value string) (Platform, error) {
	p, ok := supportedPlatforms[value]
	if !ok {
		allowed := make([]string, 0, len(supportedPlatforms))
		for name := range supportedPlatforms {
			allowed = append(allowed, name)
		}
		sort.Strings(allowed)
		return Platform{}, fmt.Errorf("unsupported platform %q (allowed: %s)", value, strings.Join(allowed, ", "))
	}
	return p, nil
}

// ParsePlatforms 解析平台矩阵参数。空字符串使用生产默认矩阵；
// current 只取当前宿主机平台且不能与其他值混用；重复项按集合去重并排序。
func ParsePlatforms(spec, hostOS, hostArch string) ([]Platform, error) {
	spec = strings.TrimSpace(spec)
	if spec == "" {
		spec = DefaultPlatformSpec
	}
	if spec == "current" {
		p, err := ParsePlatform(hostOS + "/" + hostArch)
		if err != nil {
			return nil, fmt.Errorf("current host platform cannot be built: %w", err)
		}
		return []Platform{p}, nil
	}
	seen := make(map[string]Platform)
	for _, token := range strings.Split(spec, ",") {
		name := strings.TrimSpace(token)
		if name == "" {
			return nil, fmt.Errorf("invalid platforms %q: empty element", spec)
		}
		if name == "current" {
			return nil, fmt.Errorf("platforms element \"current\" must be used alone")
		}
		p, err := ParsePlatform(name)
		if err != nil {
			return nil, err
		}
		seen[p.String()] = p
	}
	if len(seen) == 0 {
		return nil, fmt.Errorf("platforms must not be empty")
	}
	out := make([]Platform, 0, len(seen))
	for _, p := range seen {
		out = append(out, p)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].String() < out[j].String() })
	return out, nil
}

// ArtifactFileName 返回某版本某平台的制品文件名。
func ArtifactFileName(version string, p Platform) string {
	return fmt.Sprintf("%s_%s_%s_%s", ReleaseName, version, p.OS, p.Arch)
}
