package formula

import (
	"testing"

	"metaweave/internal/platform/decimal"
)

func evalExpr(t *testing.T, src string, ctx Context) any {
	t.Helper()
	node, err := NewParser(src).Parse()
	if err != nil {
		t.Fatalf("parse %q: %v", src, err)
	}
	v, err := NewEvaluator().Eval(node, ctx)
	if err != nil {
		t.Fatalf("eval %q: %v", src, err)
	}
	return v
}

func TestEvalArithmetic(t *testing.T) {
	v := evalExpr(t, "1 + 2 * 3", MapContext{})
	if d, ok := v.(decimal.Decimal); !ok || d.Cmp(decimal.New(7, 0)) != 0 {
		t.Fatalf("expected 7, got %v", v)
	}
}

func TestEvalDecimal(t *testing.T) {
	v := evalExpr(t, "10.5 / 2.0", MapContext{})
	if d, ok := v.(decimal.Decimal); !ok || d.FloatString(2) != "5.25" {
		t.Fatalf("expected 5.25, got %v", v)
	}
}

func TestEvalFieldRef(t *testing.T) {
	v := evalExpr(t, "price * quantity", MapContext{
		"price":    decimal.New(25, 0),
		"quantity": IntValue(4),
	})
	if d, ok := v.(decimal.Decimal); !ok || d.Cmp(decimal.New(100, 0)) != 0 {
		t.Fatalf("expected 100, got %v", v)
	}
}

func TestEvalConditional(t *testing.T) {
	v := evalExpr(t, "qty > 10 ? 1 : 0", MapContext{"qty": IntValue(15)})
	if i, ok := v.(IntValue); !ok || i != 1 {
		t.Fatalf("expected 1, got %v", v)
	}
}

func TestEvalCoalesce(t *testing.T) {
	v := evalExpr(t, "coalesce(missing, 42)", MapContext{})
	if i, ok := v.(IntValue); !ok || i != 42 {
		t.Fatalf("expected 42, got %v", v)
	}
}

func TestEvalStringConcat(t *testing.T) {
	v := evalExpr(t, `"hello" + " " + "world"`, MapContext{})
	if s, ok := v.(StringValue); !ok || s != "hello world" {
		t.Fatalf("expected 'hello world', got %v", v)
	}
}

func TestEvalLimits(t *testing.T) {
	node, _ := NewParser("1 + 2").Parse()
	ev := NewEvaluator()
	ev.MaxNodes = 1
	if _, err := ev.Eval(node, MapContext{}); err == nil {
		t.Fatal("expected node limit error")
	}
}
