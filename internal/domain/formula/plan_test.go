package formula

import (
	"reflect"
	"testing"
)

func TestPlanOrdersDependencies(t *testing.T) {
	order, err := Plan(map[string]string{
		"quad":   "double * 2",
		"double": "base * 2",
		"total":  "quad + base",
	})
	if err != nil {
		t.Fatalf("plan: %v", err)
	}
	pos := make(map[string]int, len(order))
	for i, id := range order {
		pos[id] = i
	}
	if pos["double"] > pos["quad"] || pos["quad"] > pos["total"] {
		t.Fatalf("dependencies not ordered before dependents: %v", order)
	}
}

func TestPlanIsDeterministic(t *testing.T) {
	formulas := map[string]string{"a": "1", "b": "2", "c": "a + b"}
	first, err := Plan(formulas)
	if err != nil {
		t.Fatalf("plan: %v", err)
	}
	for i := 0; i < 20; i++ {
		next, err := Plan(formulas)
		if err != nil {
			t.Fatalf("plan: %v", err)
		}
		if !reflect.DeepEqual(first, next) {
			t.Fatalf("order is not deterministic: %v vs %v", first, next)
		}
	}
}

func TestPlanRejectsCycle(t *testing.T) {
	_, err := Plan(map[string]string{"a": "b + 1", "b": "a + 1"})
	if err == nil {
		t.Fatal("expected cycle error")
	}
}

func TestPlanRejectsSelfReference(t *testing.T) {
	_, err := Plan(map[string]string{"a": "a + 1"})
	if err == nil {
		t.Fatal("expected self-reference error")
	}
}

func TestPlanIgnoresNonFormulaReferences(t *testing.T) {
	order, err := Plan(map[string]string{"sum": "price * qty"})
	if err != nil {
		t.Fatalf("plan: %v", err)
	}
	if len(order) != 1 || order[0] != "sum" {
		t.Fatalf("unexpected order: %v", order)
	}
}
