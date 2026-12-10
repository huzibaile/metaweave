// Package semver 实现包清单（ADR-024）所需的最小语义化版本与
// 版本范围规则：MAJOR.MINOR.PATCH，可带预发布后缀，以及
// 诸如 ">=1.2.0 <2.0.0" 的合取比较器范围。范围必须声明上界，
// 稳定范围绝不匹配预发布版本。
package semver

import (
	"fmt"
	"strconv"
	"strings"
)

// Version 是解析后的语义化版本。
type Version struct {
	Major      int
	Minor      int
	Patch      int
	Prerelease string
}

// Parse 解析 MAJOR.MINOR.PATCH[-prerelease] 格式的版本字符串。
func Parse(s string) (Version, error) {
	var v Version
	rest := s
	if i := strings.IndexByte(rest, '-'); i >= 0 {
		v.Prerelease = rest[i+1:]
		rest = rest[:i]
		if v.Prerelease == "" {
			return v, fmt.Errorf("version %q: empty prerelease", s)
		}
	}
	if strings.Contains(rest, "+") {
		return v, fmt.Errorf("version %q: build metadata is not supported", s)
	}
	parts := strings.Split(rest, ".")
	if len(parts) != 3 {
		return v, fmt.Errorf("version %q: expected MAJOR.MINOR.PATCH", s)
	}
	nums := make([]int, 3)
	for i, p := range parts {
		n, err := parseNumeric(p)
		if err != nil {
			return v, fmt.Errorf("version %q: %v", s, err)
		}
		nums[i] = n
	}
	v.Major, v.Minor, v.Patch = nums[0], nums[1], nums[2]
	return v, nil
}

// MustParse 解析 s，出错时 panic；用于测试和常量。
func MustParse(s string) Version {
	v, err := Parse(s)
	if err != nil {
		panic(err)
	}
	return v
}

// parseNumeric 解析不带前导零的数字标识符。
func parseNumeric(s string) (int, error) {
	if s == "" {
		return 0, fmt.Errorf("empty numeric component")
	}
	if len(s) > 1 && s[0] == '0' {
		return 0, fmt.Errorf("component %q has a leading zero", s)
	}
	for _, c := range s {
		if c < '0' || c > '9' {
			return 0, fmt.Errorf("component %q is not numeric", s)
		}
	}
	n, err := strconv.Atoi(s)
	if err != nil {
		return 0, fmt.Errorf("component %q out of range", s)
	}
	return n, nil
}

// String 返回 v 的规范字符串形式。
func (v Version) String() string {
	if v.Prerelease != "" {
		return fmt.Sprintf("%d.%d.%d-%s", v.Major, v.Minor, v.Patch, v.Prerelease)
	}
	return fmt.Sprintf("%d.%d.%d", v.Major, v.Minor, v.Patch)
}

// IsPrerelease 报告 v 是否带有预发布后缀。
func (v Version) IsPrerelease() bool { return v.Prerelease != "" }

// Compare 按 semver 2.0.0 优先级规则对两个版本排序。
func Compare(a, b Version) int {
	if a.Major != b.Major {
		return cmpInt(a.Major, b.Major)
	}
	if a.Minor != b.Minor {
		return cmpInt(a.Minor, b.Minor)
	}
	if a.Patch != b.Patch {
		return cmpInt(a.Patch, b.Patch)
	}
	return comparePrerelease(a.Prerelease, b.Prerelease)
}

// comparePrerelease 对预发布标识符排序；正式版本排在其
// 任何预发布版本之后。
func comparePrerelease(a, b string) int {
	if a == b {
		return 0
	}
	if a == "" {
		return 1
	}
	if b == "" {
		return -1
	}
	as, bs := strings.Split(a, "."), strings.Split(b, ".")
	for i := 0; i < len(as) && i < len(bs); i++ {
		ai, bi := as[i], bs[i]
		an, aErr := strconv.Atoi(ai)
		bn, bErr := strconv.Atoi(bi)
		switch {
		case aErr == nil && bErr == nil:
			if an != bn {
				return cmpInt(an, bn)
			}
		case aErr == nil:
			return -1 // 数字标识符排在字母数字标识符之前
		case bErr == nil:
			return 1
		default:
			if ai != bi {
				return strings.Compare(ai, bi)
			}
		}
	}
	return cmpInt(len(as), len(bs))
}

func cmpInt(a, b int) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	}
	return 0
}

// comparator 是诸如 ">=1.2.0" 的单个范围原子。
type comparator struct {
	op string
	v  Version
}

// Range 是带强制上界的比较器合取。
type Range struct {
	comparators []comparator
}

// ParseRange 解析以空格分隔的比较器合取。
// 裸版本表示精确相等。范围必须至少包含一个
// 上界（"<" 或 "<="）；可用精确版本锁定某个发布。
func ParseRange(s string) (Range, error) {
	var r Range
	fields := strings.Fields(s)
	if len(fields) == 0 {
		return r, fmt.Errorf("range is empty")
	}
	hasUpper := false
	for _, f := range fields {
		op := "="
		vs := f
		for _, prefix := range []string{">=", "<=", ">", "<", "="} {
			if strings.HasPrefix(f, prefix) {
				op = prefix
				vs = strings.TrimPrefix(f, prefix)
				break
			}
		}
		v, err := Parse(vs)
		if err != nil {
			return r, fmt.Errorf("range %q: %v", s, err)
		}
		if op == "<" || op == "<=" {
			hasUpper = true
		}
		r.comparators = append(r.comparators, comparator{op: op, v: v})
	}
	if !hasUpper {
		return r, fmt.Errorf("range %q must declare an upper bound", s)
	}
	return r, nil
}

// String 返回规范的版本范围表达式。
func (r Range) String() string {
	parts := make([]string, len(r.comparators))
	for i, c := range r.comparators {
		parts[i] = c.op + c.v.String()
	}
	return strings.Join(parts, " ")
}

// Match 报告 v 是否满足每个比较器。预发布版本
// 仅当范围在同一发布三元组上带有精确比较器时才匹配。
func (r Range) Match(v Version) bool {
	if v.IsPrerelease() && !r.matchesPrerelease(v) {
		return false
	}
	for _, c := range r.comparators {
		cmp := Compare(v, c.v)
		var ok bool
		switch c.op {
		case "=":
			ok = cmp == 0
		case ">":
			ok = cmp > 0
		case ">=":
			ok = cmp >= 0
		case "<":
			ok = cmp < 0
		case "<=":
			ok = cmp <= 0
		}
		if !ok {
			return false
		}
	}
	return true
}

// matchesPrerelease 实现预发布例外：预发布版本只能
// 进入以 "=" 指明其精确发布三元组的范围。
func (r Range) matchesPrerelease(v Version) bool {
	for _, c := range r.comparators {
		if c.op == "=" && c.v.Major == v.Major && c.v.Minor == v.Minor &&
			c.v.Patch == v.Patch && c.v.Prerelease == v.Prerelease {
			return true
		}
	}
	return false
}
