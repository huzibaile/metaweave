package decimal

import (
	"testing"
)

func TestDecimalArithmetic(t *testing.T) {
	a := New(100, 2) // 1.00
	b := New(50, 2)  // 0.50

	if got := a.Add(b).FloatString(2); got != "1.50" {
		t.Fatalf("add: got %s", got)
	}
	if got := a.Sub(b).FloatString(2); got != "0.50" {
		t.Fatalf("sub: got %s", got)
	}
	if got := a.Mul(b).FloatString(2); got != "0.50" {
		t.Fatalf("mul: got %s", got)
	}
	div, err := a.Div(b)
	if err != nil {
		t.Fatalf("div: %v", err)
	}
	if got := div.FloatString(2); got != "2.00" {
		t.Fatalf("div: got %s", got)
	}
}

func TestDecimalFromString(t *testing.T) {
	d, err := FromString("123.456")
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if got := d.FloatString(3); got != "123.456" {
		t.Fatalf("got %s", got)
	}
}

func TestDecimalDivideByZero(t *testing.T) {
	_, err := New(1, 0).Div(New(0, 0))
	if err == nil {
		t.Fatal("expected divide by zero error")
	}
}
