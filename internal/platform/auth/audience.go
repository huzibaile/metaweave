package auth

import (
	"encoding/json"
	"strings"
)

// cleanAudience 去空白、去重并保持顺序。
func cleanAudience(values []string) []string {
	seen := make(map[string]bool, len(values))
	out := make([]string, 0, len(values))
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value == "" || seen[value] {
			continue
		}
		seen[value] = true
		out = append(out, value)
	}
	return out
}

// audienceAllowed 在未配置期望受众时放行；否则令牌 aud 必须包含其一。
// 支持字符串与字符串数组两种标准声明形式；无法解析时拒绝。
func audienceAllowed(raw json.RawMessage, expected []string) bool {
	if len(expected) == 0 {
		return true
	}
	if len(raw) == 0 || string(raw) == "null" {
		return false
	}
	var single string
	if err := json.Unmarshal(raw, &single); err == nil {
		return containsAudience(expected, single)
	}
	var list []string
	if err := json.Unmarshal(raw, &list); err != nil {
		return false
	}
	for _, value := range list {
		if containsAudience(expected, value) {
			return true
		}
	}
	return false
}

func containsAudience(values []string, target string) bool {
	for _, value := range values {
		if value == target {
			return true
		}
	}
	return false
}
