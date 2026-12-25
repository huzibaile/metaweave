package registry

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/huzibaile/metaweave/internal/platform/semver"
)

var (
	namespacePattern  = regexp.MustCompile(`^[a-z][a-z0-9_]{0,47}$`)
	namePattern       = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9._-]{0,126}[a-z0-9])?$`)
	prereleasePattern = regexp.MustCompile(`^[0-9A-Za-z-]+(?:\.[0-9A-Za-z-]+)*$`)
	keyIDPattern      = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:@/-]{0,127}$`)
)

// ValidateNamespace 只接受规范小写的 namespace（与 metadata 校验一致），
// 不允许大写别名，保证唯一性不依赖数据库排序规则。
func ValidateNamespace(namespace string) error {
	if !namespacePattern.MatchString(namespace) {
		return fmt.Errorf("%w: namespace %q must match %s", ErrInvalidInput, namespace, namespacePattern.String())
	}
	return nil
}

// ValidateName 只接受规范小写的包名，首尾为字母数字，中间允许点/下划线/连字符。
// 拒绝 "."/".." 片段以防路径穿越；规范形式同时是 URL 路径段。
func ValidateName(name string) error {
	if !namePattern.MatchString(name) || strings.Contains(name, "..") {
		return fmt.Errorf("%w: name %q must match %s and must not contain '..'", ErrInvalidInput, name, namePattern.String())
	}
	return nil
}

// ValidateVersion 复用 internal/platform/semver 解析，并额外收紧预发布标识符的
// 字符集（SemVer 2.0.0 的 ASCII 字母数字与连字符），同时要求规范拼写，避免
// 同一语义版本出现多个可寻址字符串或路径分隔符。
func ValidateVersion(version string) error {
	if version == "" {
		return fmt.Errorf("%w: version is required", ErrInvalidInput)
	}
	if len(version) > 128 {
		return fmt.Errorf("%w: version exceeds 128 bytes", ErrInvalidInput)
	}
	parsed, err := semver.Parse(version)
	if err != nil {
		return fmt.Errorf("%w: version %q is not valid semver: %v", ErrInvalidInput, version, err)
	}
	if parsed.String() != version {
		return fmt.Errorf("%w: version %q must use canonical semver spelling", ErrInvalidInput, version)
	}
	if parsed.Prerelease != "" {
		if !prereleasePattern.MatchString(parsed.Prerelease) {
			return fmt.Errorf("%w: version %q has invalid prerelease identifiers", ErrInvalidInput, version)
		}
		for _, identifier := range strings.Split(parsed.Prerelease, ".") {
			if isNumericIdentifier(identifier) && len(identifier) > 1 && identifier[0] == '0' {
				return fmt.Errorf("%w: version %q has numeric prerelease identifier with leading zero", ErrInvalidInput, version)
			}
		}
	}
	return nil
}

func isNumericIdentifier(identifier string) bool {
	if identifier == "" {
		return false
	}
	for _, r := range identifier {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

// ValidateIdentity 校验完整制品坐标。
func ValidateIdentity(namespace, name, version string) error {
	if err := ValidateNamespace(namespace); err != nil {
		return err
	}
	if err := ValidateName(name); err != nil {
		return err
	}
	if err := ValidateVersion(version); err != nil {
		return err
	}
	return nil
}

// ValidateKeyID 校验注册表 key id 的字符集与长度。key id 不参与文件系统路径，
// 但限制字符集可避免日志/查询注入并保证签名者身份的规范表示。
func ValidateKeyID(keyID string) error {
	if len(keyID) > MaxKeyIDLength || !keyIDPattern.MatchString(keyID) {
		return fmt.Errorf("%w: keyId must be 1..%d characters matching %s", ErrInvalidInput, MaxKeyIDLength, keyIDPattern.String())
	}
	return nil
}

// CompareVersion 按 SemVer 优先级比较两个已校验的版本；解析失败时退化为字典序。
func CompareVersion(a, b string) int {
	pa, errA := semver.Parse(a)
	pb, errB := semver.Parse(b)
	if errA != nil || errB != nil {
		return strings.Compare(a, b)
	}
	return semver.Compare(pa, pb)
}
