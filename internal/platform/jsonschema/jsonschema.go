// Package jsonschema 提供受控 AI 所需的 JSON Schema 子集校验。
//
// 平台不引入第三方 Schema 库，以保证离线构建与供应链可控。
// 支持的子集包括：type（单一类型）、properties、required、
// additionalProperties（布尔）、items、enum、const、pattern、
// minLength/maxLength、minimum/maximum、minItems/maxItems。
// 未识别的关键字（如 $ref、oneOf、allOf）在编译阶段直接拒绝，
// 避免“看起来生效、实际未校验”的静默失效。
package jsonschema

import (
	"errors"
	"fmt"
	"math"
	"reflect"
	"regexp"
	"sort"
	"strings"
)

// 支持的 JSON 类型名称。
const (
	typeObject  = "object"
	typeArray   = "array"
	typeString  = "string"
	typeInteger = "integer"
	typeNumber  = "number"
	typeBoolean = "boolean"
	typeNull    = "null"
)

// 允许出现的关键字白名单。
var allowedKeywords = map[string]bool{
	"type":                 true,
	"properties":           true,
	"required":             true,
	"additionalProperties": true,
	"items":                true,
	"enum":                 true,
	"const":                true,
	"pattern":              true,
	"minLength":            true,
	"maxLength":            true,
	"minimum":              true,
	"maximum":              true,
	"minItems":             true,
	"maxItems":             true,
	"title":                true,
	"description":          true,
}

// Schema 是已编译的 JSON Schema 子集。
type Schema struct {
	raw map[string]any
}

// ValidationError 描述某个字段校验失败的位置与原因。
type ValidationError struct {
	Path    string `json:"path"`
	Message string `json:"message"`
}

// Error 实现 error 接口。
func (e *ValidationError) Error() string {
	return fmt.Sprintf("%s: %s", e.Path, e.Message)
}

// Compile 校验并编译 JSON Schema 子集，遇到不支持的关键字直接报错。
func Compile(raw map[string]any) (*Schema, error) {
	if raw == nil {
		return nil, errors.New("schema 必须是 JSON 对象")
	}
	s := &Schema{raw: raw}
	if err := s.check("$"); err != nil {
		return nil, err
	}
	return s, nil
}

// MustCompile 编译 Schema，供测试与内置契约使用。
func MustCompile(raw map[string]any) *Schema {
	s, err := Compile(raw)
	if err != nil {
		panic(err)
	}
	return s
}

// Raw 返回原始 Schema 定义。
func (s *Schema) Raw() map[string]any {
	return s.raw
}

// check 递归检查 Schema 结构。
func (s *Schema) check(path string) error {
	for keyword := range s.raw {
		if !allowedKeywords[keyword] {
			return fmt.Errorf("%s: 不支持的 Schema 关键字 %q", path, keyword)
		}
	}

	if rawType, ok := s.raw["type"]; ok {
		name, ok := rawType.(string)
		if !ok {
			return fmt.Errorf("%s.type: 必须是字符串", path)
		}
		if !validType(name) {
			return fmt.Errorf("%s.type: 不支持的类型 %q", path, name)
		}
	}

	if rawProps, ok := s.raw["properties"]; ok {
		props, ok := rawProps.(map[string]any)
		if !ok {
			return fmt.Errorf("%s.properties: 必须是对象", path)
		}
		keys := make([]string, 0, len(props))
		for key := range props {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		for _, key := range keys {
			sub, ok := props[key].(map[string]any)
			if !ok {
				return fmt.Errorf("%s.properties.%s: 必须是对象", path, key)
			}
			if err := (&Schema{raw: sub}).check(path + ".properties." + key); err != nil {
				return err
			}
		}
	}

	if rawRequired, ok := s.raw["required"]; ok {
		required, ok := rawRequired.([]any)
		if !ok {
			return fmt.Errorf("%s.required: 必须是数组", path)
		}
		for _, item := range required {
			if _, ok := item.(string); !ok {
				return fmt.Errorf("%s.required: 元素必须是字符串", path)
			}
		}
	}

	if rawAdditional, ok := s.raw["additionalProperties"]; ok {
		if _, ok := rawAdditional.(bool); !ok {
			return fmt.Errorf("%s.additionalProperties: 仅支持布尔值", path)
		}
	}

	if rawItems, ok := s.raw["items"]; ok {
		sub, ok := rawItems.(map[string]any)
		if !ok {
			return fmt.Errorf("%s.items: 必须是对象", path)
		}
		if err := (&Schema{raw: sub}).check(path + ".items"); err != nil {
			return err
		}
	}

	if rawEnum, ok := s.raw["enum"]; ok {
		values, ok := rawEnum.([]any)
		if !ok || len(values) == 0 {
			return fmt.Errorf("%s.enum: 必须是非空数组", path)
		}
	}

	if rawPattern, ok := s.raw["pattern"]; ok {
		pattern, ok := rawPattern.(string)
		if !ok {
			return fmt.Errorf("%s.pattern: 必须是字符串", path)
		}
		if _, err := regexp.Compile(pattern); err != nil {
			return fmt.Errorf("%s.pattern: 正则表达式非法: %w", path, err)
		}
	}

	for _, keyword := range []string{"minLength", "maxLength", "minItems", "maxItems"} {
		if raw, ok := s.raw[keyword]; ok {
			if _, ok := toNonNegativeInt(raw); !ok {
				return fmt.Errorf("%s.%s: 必须是非负整数", path, keyword)
			}
		}
	}
	for _, keyword := range []string{"minimum", "maximum"} {
		if raw, ok := s.raw[keyword]; ok {
			if _, ok := toFloat(raw); !ok {
				return fmt.Errorf("%s.%s: 必须是数字", path, keyword)
			}
		}
	}
	if rawMin, ok := s.raw["minLength"]; ok {
		if rawMax, ok := s.raw["maxLength"]; ok {
			minLen, _ := toNonNegativeInt(rawMin)
			maxLen, _ := toNonNegativeInt(rawMax)
			if minLen > maxLen {
				return fmt.Errorf("%s: minLength 不能大于 maxLength", path)
			}
		}
	}
	if rawMin, ok := s.raw["minItems"]; ok {
		if rawMax, ok := s.raw["maxItems"]; ok {
			minItems, _ := toNonNegativeInt(rawMin)
			maxItems, _ := toNonNegativeInt(rawMax)
			if minItems > maxItems {
				return fmt.Errorf("%s: minItems 不能大于 maxItems", path)
			}
		}
	}
	if rawMin, ok := s.raw["minimum"]; ok {
		if rawMax, ok := s.raw["maximum"]; ok {
			minValue, _ := toFloat(rawMin)
			maxValue, _ := toFloat(rawMax)
			if minValue > maxValue {
				return fmt.Errorf("%s: minimum 不能大于 maximum", path)
			}
		}
	}
	return nil
}

// Validate 校验一个已解码的 JSON 值。
func (s *Schema) Validate(value any) error {
	return s.validate("$", value)
}

func (s *Schema) validate(path string, value any) error {
	if rawType, ok := s.raw["type"]; ok {
		name := rawType.(string)
		if !matchesType(name, value) {
			return &ValidationError{Path: path, Message: fmt.Sprintf("类型必须是 %s", name)}
		}
	}

	if rawEnum, ok := s.raw["enum"]; ok {
		if !containsValue(rawEnum.([]any), value) {
			return &ValidationError{Path: path, Message: "取值不在枚举范围内"}
		}
	}

	if rawConst, ok := s.raw["const"]; ok {
		if !equalJSON(rawConst, value) {
			return &ValidationError{Path: path, Message: "取值必须等于 const"}
		}
	}

	if str, ok := value.(string); ok {
		if rawMin, ok := s.raw["minLength"]; ok {
			minLen, _ := toNonNegativeInt(rawMin)
			if len([]rune(str)) < minLen {
				return &ValidationError{Path: path, Message: fmt.Sprintf("长度不能小于 %d", minLen)}
			}
		}
		if rawMax, ok := s.raw["maxLength"]; ok {
			maxLen, _ := toNonNegativeInt(rawMax)
			if len([]rune(str)) > maxLen {
				return &ValidationError{Path: path, Message: fmt.Sprintf("长度不能大于 %d", maxLen)}
			}
		}
		if rawPattern, ok := s.raw["pattern"]; ok {
			if matched, _ := regexp.MatchString(rawPattern.(string), str); !matched {
				return &ValidationError{Path: path, Message: "格式不匹配 pattern"}
			}
		}
	}

	if number, ok := toFloat(value); ok {
		if rawMin, ok := s.raw["minimum"]; ok {
			minValue, _ := toFloat(rawMin)
			if number < minValue {
				return &ValidationError{Path: path, Message: fmt.Sprintf("不能小于 %v", minValue)}
			}
		}
		if rawMax, ok := s.raw["maximum"]; ok {
			maxValue, _ := toFloat(rawMax)
			if number > maxValue {
				return &ValidationError{Path: path, Message: fmt.Sprintf("不能大于 %v", maxValue)}
			}
		}
	}

	if object, ok := value.(map[string]any); ok {
		if rawRequired, ok := s.raw["required"]; ok {
			for _, item := range rawRequired.([]any) {
				key := item.(string)
				if _, exists := object[key]; !exists {
					return &ValidationError{Path: path + "." + key, Message: "必填字段缺失"}
				}
			}
		}
		props, _ := s.raw["properties"].(map[string]any)
		keys := make([]string, 0, len(object))
		for key := range object {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		for _, key := range keys {
			child := object[key]
			if rawSub, ok := props[key]; ok {
				sub := &Schema{raw: rawSub.(map[string]any)}
				if err := sub.validate(path+"."+key, child); err != nil {
					return err
				}
				continue
			}
			if rawAdditional, ok := s.raw["additionalProperties"]; ok {
				if allowed, _ := rawAdditional.(bool); !allowed {
					return &ValidationError{Path: path + "." + key, Message: "不允许出现该字段"}
				}
			}
		}
	}

	if array, ok := value.([]any); ok {
		if rawMin, ok := s.raw["minItems"]; ok {
			minItems, _ := toNonNegativeInt(rawMin)
			if len(array) < minItems {
				return &ValidationError{Path: path, Message: fmt.Sprintf("元素数量不能小于 %d", minItems)}
			}
		}
		if rawMax, ok := s.raw["maxItems"]; ok {
			maxItems, _ := toNonNegativeInt(rawMax)
			if len(array) > maxItems {
				return &ValidationError{Path: path, Message: fmt.Sprintf("元素数量不能大于 %d", maxItems)}
			}
		}
		if rawItems, ok := s.raw["items"]; ok {
			sub := &Schema{raw: rawItems.(map[string]any)}
			for index, child := range array {
				if err := sub.validate(fmt.Sprintf("%s[%d]", path, index), child); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

func validType(name string) bool {
	switch name {
	case typeObject, typeArray, typeString, typeInteger, typeNumber, typeBoolean, typeNull:
		return true
	}
	return false
}

func matchesType(name string, value any) bool {
	if value == nil {
		return name == typeNull
	}
	switch name {
	case typeObject:
		_, ok := value.(map[string]any)
		return ok
	case typeArray:
		_, ok := value.([]any)
		return ok
	case typeString:
		_, ok := value.(string)
		return ok
	case typeBoolean:
		_, ok := value.(bool)
		return ok
	case typeNull:
		return false
	case typeInteger:
		number, ok := toFloat(value)
		return ok && number == math.Trunc(number)
	case typeNumber:
		_, ok := toFloat(value)
		return ok
	}
	return false
}

func toFloat(value any) (float64, bool) {
	switch number := value.(type) {
	case float64:
		return number, true
	case float32:
		return float64(number), true
	case int:
		return float64(number), true
	case int32:
		return float64(number), true
	case int64:
		return float64(number), true
	case uint:
		return float64(number), true
	case uint64:
		return float64(number), true
	}
	return 0, false
}

func toNonNegativeInt(value any) (int, bool) {
	number, ok := toFloat(value)
	if !ok || number < 0 || number != math.Trunc(number) || number > math.MaxInt32 {
		return 0, false
	}
	return int(number), true
}

func containsValue(values []any, value any) bool {
	for _, candidate := range values {
		if equalJSON(candidate, value) {
			return true
		}
	}
	return false
}

// equalJSON 比较两个 JSON 值，数字统一按 float64 处理。
func equalJSON(left, right any) bool {
	if leftNumber, ok := toFloat(left); ok {
		if rightNumber, ok := toFloat(right); ok {
			return leftNumber == rightNumber
		}
		return false
	}
	leftObject, leftIsObject := left.(map[string]any)
	rightObject, rightIsObject := right.(map[string]any)
	if leftIsObject || rightIsObject {
		if !leftIsObject || !rightIsObject || len(leftObject) != len(rightObject) {
			return false
		}
		for key, leftValue := range leftObject {
			rightValue, ok := rightObject[key]
			if !ok || !equalJSON(leftValue, rightValue) {
				return false
			}
		}
		return true
	}
	leftArray, leftIsArray := left.([]any)
	rightArray, rightIsArray := right.([]any)
	if leftIsArray || rightIsArray {
		if !leftIsArray || !rightIsArray || len(leftArray) != len(rightArray) {
			return false
		}
		for index := range leftArray {
			if !equalJSON(leftArray[index], rightArray[index]) {
				return false
			}
		}
		return true
	}
	return reflect.DeepEqual(left, right)
}

// ErrorMessages 将校验错误转换为便于 API 返回的字段消息。
func ErrorMessages(err error) []string {
	var validation *ValidationError
	if errors.As(err, &validation) {
		return []string{strings.TrimSpace(validation.Error())}
	}
	if err == nil {
		return nil
	}
	return []string{err.Error()}
}
