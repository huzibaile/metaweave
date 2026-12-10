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

func TestDecimalMarshalJSON(t *testing.T) {
	cases := []struct {
		name string
		in   Decimal
		want string
	}{
		{"integer", New(5, 0), "5"},
		{"finite", New(125, 2), "1.25"},
		{"trailing zero", New(150, 2), "1.5"},
		{"negative", New(-125, 2), "-1.25"},
		{"small", New(1, 2), "0.01"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := tc.in.MarshalJSON()
			if err != nil {
				t.Fatalf("marshal: %v", err)
			}
			if string(got) != tc.want {
				t.Fatalf("got %s, want %s", got, tc.want)
			}
		})
	}
}

func TestDecimalMarshalJSONRepeating(t *testing.T) {
	d, err := New(1, 0).Div(New(3, 0))
	if err != nil {
		t.Fatalf("div: %v", err)
	}
	got, err := d.MarshalJSON()
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if string(got) != `"1/3"` {
		t.Fatalf("got %s", got)
	}
}
