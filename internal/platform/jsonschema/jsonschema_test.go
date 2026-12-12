package jsonschema

import (
	"encoding/json"
	"errors"
	"testing"
)

func decode(t *testing.T, raw string) map[string]any {
	t.Helper()
	var value map[string]any
	if err := json.Unmarshal([]byte(raw), &value); err != nil {
		t.Fatalf("decode schema: %v", err)
	}
	return value
}

func TestCompileRejectsUnsupportedKeywords(t *testing.T) {
	for _, keyword := range []string{"$ref", "oneOf", "allOf", "anyOf"} {
		raw := map[string]any{keyword: map[string]any{}}
		if _, err := Compile(raw); err == nil {
			t.Fatalf("expected %s to be rejected", keyword)
		}
	}
}

func TestCompileRejectsInvalidDefinition(t *testing.T) {
	cases := []map[string]any{
		{"type": "date"},
		{"type": []any{"string"}},
		{"properties": []any{}},
		{"required": "name"},
		{"items": "string"},
		{"enum": []any{}},
		{"pattern": "["},
		{"minLength": -1},
		{"minimum": "0"},
		{"minLength": 5, "maxLength": 2},
	}
	for _, raw := range cases {
		if _, err := Compile(raw); err == nil {
			t.Fatalf("expected schema %v to be rejected", raw)
		}
	}
}

func TestValidateObjectRequiredAndAdditionalProperties(t *testing.T) {
	schema := MustCompile(decode(t, `{
		"type": "object",
		"properties": {"name": {"type": "string", "minLength": 1}},
		"required": ["name"],
		"additionalProperties": false
	}`))

	valid := map[string]any{"name": "工单"}
	if err := schema.Validate(valid); err != nil {
		t.Fatalf("expected valid object: %v", err)
	}

	err := schema.Validate(map[string]any{"extra": true})
	var validation *ValidationError
	if !errors.As(err, &validation) || validation.Path != "$.name" || validation.Message != "必填字段缺失" {
		t.Fatalf("expected missing required field, got %v", err)
	}

	err = schema.Validate(map[string]any{"name": "工单", "extra": true})
	if !errors.As(err, &validation) || validation.Path != "$.extra" {
		t.Fatalf("expected undeclared field rejection, got %v", err)
	}
}

func TestValidateNestedArrayAndEnum(t *testing.T) {
	schema := MustCompile(decode(t, `{
		"type": "object",
		"properties": {
			"items": {
				"type": "array",
				"minItems": 1,
				"maxItems": 2,
				"items": {
					"type": "object",
					"properties": {
						"level": {"type": "string", "enum": ["low", "high"]},
						"count": {"type": "integer", "minimum": 1}
					},
					"required": ["level"]
				}
			}
		},
		"required": ["items"]
	}`))

	valid := map[string]any{"items": []any{map[string]any{"level": "high", "count": float64(3)}}}
	if err := schema.Validate(valid); err != nil {
		t.Fatalf("expected valid value: %v", err)
	}

	invalidEnum := map[string]any{"items": []any{map[string]any{"level": "urgent"}}}
	err := schema.Validate(invalidEnum)
	var validation *ValidationError
	if !errors.As(err, &validation) || validation.Path != "$.items[0].level" {
		t.Fatalf("expected nested enum error, got %v", err)
	}

	notInteger := map[string]any{"items": []any{map[string]any{"level": "low", "count": 1.5}}}
	if err := schema.Validate(notInteger); err == nil {
		t.Fatal("expected non-integer to be rejected")
	}
}

func TestValidatePatternLengthAndConst(t *testing.T) {
	schema := MustCompile(decode(t, `{
		"type": "object",
		"properties": {
			"code": {"type": "string", "pattern": "^WO-[0-9]+$", "maxLength": 10},
			"kind": {"const": "repair"}
		}
	}`))
	if err := schema.Validate(map[string]any{"code": "WO-12", "kind": "repair"}); err != nil {
		t.Fatalf("expected valid value: %v", err)
	}
	if err := schema.Validate(map[string]any{"code": "WO-1234567890"}); err == nil {
		t.Fatal("expected maxLength violation")
	}
	if err := schema.Validate(map[string]any{"kind": "purchase"}); err == nil {
		t.Fatal("expected const violation")
	}
}

func TestValidateNumericBounds(t *testing.T) {
	schema := MustCompile(map[string]any{"type": "number", "minimum": 0, "maximum": 1})
	if err := schema.Validate(0.5); err != nil {
		t.Fatalf("expected in-bounds value: %v", err)
	}
	if err := schema.Validate(-0.1); err == nil {
		t.Fatal("expected below minimum rejection")
	}
	if err := schema.Validate(1.1); err == nil {
		t.Fatal("expected above maximum rejection")
	}
}
