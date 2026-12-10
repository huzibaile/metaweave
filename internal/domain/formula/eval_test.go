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

// collectionContext supplies scalar values and aggregate collections.
type collectionContext struct {
	values map[string]any
	rows   map[string][]map[string]any
}

func (c collectionContext) Get(name string) (any, bool) {
	v, ok := c.values[name]
	return v, ok
}

func (c collectionContext) GetCollection(name string) ([]map[string]any, bool) {
	rows, ok := c.rows[name]
	return rows, ok
}

func aggregateContext() collectionContext {
	return collectionContext{
		values: map[string]any{"title": StringValue("PO-1")},
		rows: map[string][]map[string]any{
			"items": {
				{"amount": decimal.New(10, 0)},
				{"amount": decimal.New(20, 0)},
				{"amount": decimal.New(30, 0)},
			},
		},
	}
}

func TestEvalAggregates(t *testing.T) {
	ctx := aggregateContext()
	cases := []struct {
		expr string
		want string
	}{
		{`sum(items, "amount")`, "60"},
		{`count(items)`, "3"},
		{`min(items, "amount")`, "10"},
		{`max(items, "amount")`, "30"},
		{`avg(items, "amount")`, "20"},
		{`sum(items, amount)`, "60"},
	}
	for _, tc := range cases {
		got := evalExpr(t, tc.expr, ctx)
		var text string
		switch v := got.(type) {
		case decimal.Decimal:
			text = v.FloatString(0)
		case IntValue:
			text = decimal.New(int64(v), 0).FloatString(0)
		default:
			t.Fatalf("%s: unexpected result type %T", tc.expr, got)
		}
		if text != tc.want {
			t.Fatalf("%s: expected %s, got %s", tc.expr, tc.want, text)
		}
	}
}

func TestEvalAggregateEmptyCollection(t *testing.T) {
	ctx := collectionContext{rows: map[string][]map[string]any{"items": {}}}
	if v := evalExpr(t, "count(items)", ctx); v != IntValue(0) {
		t.Fatalf("expected count 0, got %v", v)
	}
	if v := evalExpr(t, `sum(items, "amount")`, ctx); !v.(decimal.Decimal).IsZero() {
		t.Fatalf("expected sum 0, got %v", v)
	}
	if v := evalExpr(t, `avg(items, "amount")`, ctx); v != Null {
		t.Fatalf("expected avg null on empty collection, got %v", v)
	}
}

func TestEvalAggregateRejectsUnknownCollectionAndType(t *testing.T) {
	ctx := aggregateContext()
	node, _ := NewParser(`sum(missing, "amount")`).Parse()
	if _, err := NewEvaluator().Eval(node, ctx); err == nil {
		t.Fatal("expected unknown collection to fail")
	}
	textCtx := collectionContext{rows: map[string][]map[string]any{"items": {{"title": StringValue("x")}}}}
	node, _ = NewParser(`sum(items, "title")`).Parse()
	if _, err := NewEvaluator().Eval(node, textCtx); err == nil {
		t.Fatal("expected non-numeric aggregate field to fail")
	}
	node, _ = NewParser(`sum(items, "amount")`).Parse()
	if _, err := NewEvaluator().Eval(node, MapContext{}); err == nil {
		t.Fatal("expected aggregate without collection context to fail")
	}
}

func TestEvalTreatsDecimalStringsAsNumbers(t *testing.T) {
	ctx := MapContext{"qty": IntValue(2), "price": StringValue("10.5"), "rate": "0.13"}
	if v := evalExpr(t, "qty * price", ctx); v.(decimal.Decimal).Cmp(decimal.New(21, 0)) != 0 {
		t.Fatalf("expected 21, got %v", v)
	}
	if v := evalExpr(t, "qty * price * rate", ctx); v.(decimal.Decimal).Cmp(decimal.New(273, 2)) != 0 {
		t.Fatalf("expected 2.73, got %v", v)
	}
	// String operands keep string concatenation semantics.
	if v := evalExpr(t, `"1" + "2"`, MapContext{}); v != StringValue("12") {
		t.Fatalf("expected string concat, got %T %v", v, v)
	}
}
