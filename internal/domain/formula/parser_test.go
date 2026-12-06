package formula

import (
	"testing"
)

func TestParseArithmetic(t *testing.T) {
	node, err := NewParser("1 + 2 * 3").Parse()
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	bin, ok := node.(BinaryOp)
	if !ok || bin.Op != "+" {
		t.Fatalf("expected + binary op, got %+v", node)
	}
}

func TestParseConditional(t *testing.T) {
	node, err := NewParser("a > 0 ? 1 : 2").Parse()
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	_, ok := node.(Conditional)
	if !ok {
		t.Fatalf("expected conditional, got %+v", node)
	}
}

func TestParseFunction(t *testing.T) {
	node, err := NewParser("coalesce(a, 0)").Parse()
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	call, ok := node.(Call)
	if !ok || call.Name != "coalesce" || len(call.Args) != 2 {
		t.Fatalf("expected coalesce call, got %+v", node)
	}
}

func TestParseFieldRef(t *testing.T) {
	node, err := NewParser("doc.price").Parse()
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	ref, ok := node.(FieldRef)
	if !ok || ref.Name != "price" {
		t.Fatalf("expected field ref, got %+v", node)
	}
}
