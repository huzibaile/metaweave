package formula

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/huzibaile/metaweave/internal/platform/decimal"
)

// 本文件与 web/src/formula/golden.test.ts 读取同一个 golden 文件
// tests/golden/formula-golden.json，任一端结果变化都会使 CI 失败。

type goldenValueSpec struct {
	Type  string  `json:"type"`
	Value *string `json:"value"`
}

type goldenCase struct {
	Name          string                                  `json:"name"`
	Expr          string                                  `json:"expr"`
	Env           map[string]goldenValueSpec              `json:"env"`
	Collections   map[string][]map[string]goldenValueSpec `json:"collections"`
	Expect        *goldenValueSpec                        `json:"expect"`
	ErrorContains string                                  `json:"errorContains"`
}

type goldenFile struct {
	Version int          `json:"version"`
	Now     string       `json:"now"`
	Cases   []goldenCase `json:"cases"`
}

func goldenSpecToValue(t *testing.T, spec goldenValueSpec) any {
	t.Helper()
	switch spec.Type {
	case "null":
		return Null
	case "bool":
		if spec.Value == nil {
			t.Fatalf("bool golden value missing")
		}
		return BoolValue(*spec.Value == "true")
	case "int":
		i, err := strconv.ParseInt(*spec.Value, 10, 64)
		if err != nil {
			t.Fatalf("invalid int golden value %q: %v", *spec.Value, err)
		}
		return IntValue(i)
	case "decimal":
		d, err := decimal.FromString(*spec.Value)
		if err != nil {
			t.Fatalf("invalid decimal golden value %q: %v", *spec.Value, err)
		}
		return DecimalValue(d)
	case "string":
		if spec.Value == nil {
			return StringValue("")
		}
		return StringValue(*spec.Value)
	case "datetime":
		parsed, err := time.Parse(time.RFC3339Nano, *spec.Value)
		if err != nil {
			t.Fatalf("invalid datetime golden value %q: %v", *spec.Value, err)
		}
		return DateTimeValue(parsed)
	default:
		t.Fatalf("unknown golden value type %q", spec.Type)
		return nil
	}
}

type goldenContext struct {
	fields      map[string]any
	collections map[string][]map[string]any
}

func (c *goldenContext) Get(name string) (any, bool) {
	v, ok := c.fields[name]
	return v, ok
}

func (c *goldenContext) GetCollection(name string) ([]map[string]any, bool) {
	rows, ok := c.collections[name]
	return rows, ok
}

// canonicalOf 把求值结果转成 golden 的显式类型 + 规范值表示。
func canonicalOf(t *testing.T, v any) goldenValueSpec {
	t.Helper()
	switch x := v.(type) {
	case NullValue:
		return goldenValueSpec{Type: "null"}
	case BoolValue:
		s := strconv.FormatBool(bool(x))
		return goldenValueSpec{Type: "bool", Value: &s}
	case IntValue:
		s := strconv.FormatInt(int64(x), 10)
		return goldenValueSpec{Type: "int", Value: &s}
	case DecimalValue:
		b, err := json.Marshal(x)
		if err != nil {
			t.Fatalf("decimal canonical marshal: %v", err)
		}
		var s string
		if b[0] == '"' {
			if err := json.Unmarshal(b, &s); err != nil {
				t.Fatalf("decimal canonical unmarshal: %v", err)
			}
		} else {
			s = string(b)
		}
		return goldenValueSpec{Type: "decimal", Value: &s}
	case StringValue:
		s := string(x)
		return goldenValueSpec{Type: "string", Value: &s}
	case DateTimeValue:
		s := time.Time(x).UTC().Format(time.RFC3339Nano)
		return goldenValueSpec{Type: "datetime", Value: &s}
	default:
		t.Fatalf("unexpected result type %T", v)
		return goldenValueSpec{}
	}
}

func TestGoldenFormulaCases(t *testing.T) {
	path := filepath.Join("..", "..", "..", "tests", "golden", "formula-golden.json")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read golden file %s: %v", path, err)
	}
	var golden goldenFile
	if err := json.Unmarshal(raw, &golden); err != nil {
		t.Fatalf("decode golden file: %v", err)
	}
	if golden.Version != 1 {
		t.Fatalf("unsupported golden version %d", golden.Version)
	}
	now, err := time.Parse(time.RFC3339Nano, golden.Now)
	if err != nil {
		t.Fatalf("invalid golden now %q: %v", golden.Now, err)
	}
	if len(golden.Cases) < 50 {
		t.Fatalf("golden file has too few cases: %d", len(golden.Cases))
	}

	for _, c := range golden.Cases {
		t.Run(c.Name, func(t *testing.T) {
			fields := map[string]any{}
			for name, spec := range c.Env {
				fields[name] = goldenSpecToValue(t, spec)
			}
			var ctx Context
			if c.Collections == nil {
				ctx = MapContext(fields)
			} else {
				collections := map[string][]map[string]any{}
				for name, rows := range c.Collections {
					out := make([]map[string]any, 0, len(rows))
					for _, row := range rows {
						m := map[string]any{}
						for field, spec := range row {
							m[field] = goldenSpecToValue(t, spec)
						}
						out = append(out, m)
					}
					collections[name] = out
				}
				ctx = &goldenContext{fields: fields, collections: collections}
			}

			node, err := NewParser(c.Expr).Parse()
			if err == nil {
				ev := NewEvaluator()
				ev.Now = func() time.Time { return now }
				var result any
				result, err = ev.Eval(node, ctx)
				if err == nil {
					if c.Expect == nil {
						t.Fatalf("formula %q: expected error containing %q, got value %v", c.Expr, c.ErrorContains, result)
					}
					actual := canonicalOf(t, result)
					if actual.Type != c.Expect.Type || !sameGoldenValue(actual, *c.Expect) {
						t.Fatalf("formula %q: got %s(%s), want %s(%s)", c.Expr, actual.Type, deref(actual.Value), c.Expect.Type, deref(c.Expect.Value))
					}
					return
				}
			}
			if c.Expect != nil {
				t.Fatalf("formula %q: unexpected error %v", c.Expr, err)
			}
			if !strings.Contains(err.Error(), c.ErrorContains) {
				t.Fatalf("formula %q: error %q does not contain %q", c.Expr, err.Error(), c.ErrorContains)
			}
		})
	}
}

func deref(s *string) string {
	if s == nil {
		return "<nil>"
	}
	return *s
}

func sameGoldenValue(a, b goldenValueSpec) bool {
	if a.Value == nil || b.Value == nil {
		return a.Value == nil && b.Value == nil
	}
	return *a.Value == *b.Value
}
