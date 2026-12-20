package automation

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestParseDSLCanonicalizesAliasesAndPreservesTypes(t *testing.T) {
	raw := []byte(`[{"op":"set","as":"a","value":1.5},{"op":"add","var":"b","left":{"var":"a"},"right":2},{"op":"set","var":"flag","value":false},{"op":"assert","left":{"var":"flag"},"right":false,"equals":true},{"op":"set","var":"s","value":"{{input}} stays literal"}]`)
	program, err := ParseDSL(raw)
	if err != nil {
		t.Fatalf("ParseDSL: %v", err)
	}
	if len(program.Steps) != 5 {
		t.Fatalf("steps = %d, want 5", len(program.Steps))
	}
	if program.Steps[0].Var != "a" {
		t.Fatalf("as alias not normalized to var: %+v", program.Steps[0])
	}
	if name, ok := program.Steps[1].Left.VarName(); !ok || name != "a" {
		t.Fatalf("left var = %q %v", name, ok)
	}
	if number, ok := program.Steps[1].Right.LiteralNumber(); !ok || number != 2 {
		t.Fatalf("right number = %v %v", number, ok)
	}
	if value, ok := program.Steps[2].Value.LiteralBool(); !ok || value {
		t.Fatalf("bool literal = %v %v", value, ok)
	}
	if program.Steps[3].Equals == nil || !*program.Steps[3].Equals {
		t.Fatal("assert equals not retained")
	}
	canonical, err := program.Marshal()
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}
	want := `[{"op":"set","var":"a","value":1.5},{"op":"add","var":"b","left":{"var":"a"},"right":2},{"op":"set","var":"flag","value":false},{"op":"assert","left":{"var":"flag"},"right":false,"equals":true},{"op":"set","var":"s","value":"{{input}} stays literal"}]`
	if string(canonical) != want {
		t.Fatalf("canonical mismatch\n got: %s\nwant: %s", canonical, want)
	}
	again, err := ParseDSL(canonical)
	if err != nil {
		t.Fatalf("ParseDSL(canonical): %v", err)
	}
	againCanonical, _ := again.Marshal()
	if string(againCanonical) != want {
		t.Fatalf("canonicalization is not idempotent: %s", againCanonical)
	}
}

func TestParseDSLRejectsUnsafeUnknownAndOversizedPrograms(t *testing.T) {
	manySteps := make([]string, 21)
	for i := range manySteps {
		manySteps[i] = `{"op":"set","var":"a","value":1}`
	}
	waits := make([]string, 6)
	for i := range waits {
		waits[i] = `{"op":"wait","value":0}`
	}
	huge := `[{"op":"set","var":"a","value":"` + strings.Repeat("x", MaxDSLBytes) + `"}]`
	overString := `[{"op":"set","var":"a","value":"` + strings.Repeat("x", MaxStringBytes+1) + `"}]`

	cases := []struct {
		name string
		dsl  string
		want string
	}{
		{"empty", "", "required"},
		{"null root", "null", "array"},
		{"object root", "{}", "array"},
		{"script string", `"fetch('https://example.com')"`, "array"},
		{"empty steps", "[]", "at least one"},
		{"too many steps", "[" + strings.Join(manySteps, ",") + "]", "maximum is 20"},
		{"unknown op", `[{"op":"exec","value":"id"}]`, "unknown or unsupported op"},
		{"unknown field code", `[{"op":"set","var":"a","value":1,"code":"return 1"}]`, "unknown field"},
		{"unknown field as both", `[{"op":"set","var":"a","as":"b","value":1}]`, "only one of var/as"},
		{"missing op", `[{"var":"a","value":1}]`, "missing op"},
		{"op not string", `[{"op":1}]`, "op must be a string"},
		{"unknown ref", `[{"op":"set","var":"a","value":{"env":"HOME"}}]`, "unknown reference field"},
		{"array literal", `[{"op":"set","var":"a","value":[1,2]}]`, "must be a string"},
		{"null literal", `[{"op":"set","var":"a","value":null}]`, "finite number"},
		{"undefined var", `[{"op":"assert","left":{"var":"missing"},"right":1}]`, "undefined variable"},
		{"wait too long", `[{"op":"wait","value":2001}]`, "between 0 and 2000"},
		{"wait negative", `[{"op":"wait","value":-1}]`, "between 0 and 2000"},
		{"wait fractional", `[{"op":"wait","value":1.5}]`, "between 0 and 2000"},
		{"wait via variable", `[{"op":"set","var":"ms","value":5},{"op":"wait","value":{"var":"ms"}}]`, "wait requires"},
		{"too many waits", "[" + strings.Join(waits, ",") + "]", "more than 5 wait"},
		{"division by literal zero", `[{"op":"div","var":"a","left":1,"right":0}]`, "division by zero"},
		{"string too long", overString, "exceeds 4096"},
		{"number too large", `[{"op":"set","var":"a","value":1000000000000001}]`, "numeric range"},
		{"number infinity spelling", `[{"op":"set","var":"a","value":1e999}]`, "finite number"},
		{"var invalid", `[{"op":"set","var":"bad-name","value":1}]`, "var must match"},
		{"set missing var", `[{"op":"set","value":1}]`, "set requires var"},
		{"set missing value", `[{"op":"set","var":"a"}]`, "set requires value"},
		{"add missing right", `[{"op":"add","var":"a","left":1}]`, "requires right"},
		{"assert equals not bool", `[{"op":"assert","left":1,"right":1,"equals":"yes"}]`, "equals must be a boolean"},
		{"fail non-string", `[{"op":"set","var":"a","value":"x"},{"op":"fail","value":{"var":"a"}}]`, "literal string"},
		{"fail numeric", `[{"op":"fail","value":3}]`, "literal string"},
		{"dsl too large", huge, "dsl exceeds"},
		{"trailing garbage", `[{"op":"set","var":"a","value":1}] trailing`, "array"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := ParseDSL([]byte(tc.dsl))
			if err == nil {
				t.Fatalf("ParseDSL accepted %s", tc.name)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %q, want substring %q", err, tc.want)
			}
			if !strings.Contains(err.Error(), ErrInvalidInput.Error()) {
				t.Fatalf("error %q does not wrap ErrInvalidInput", err)
			}
		})
	}
}

func TestParseDSLDoesNotStringInterpolate(t *testing.T) {
	program, err := ParseDSL([]byte(`[{"op":"set","var":"a","value":"{{var}}"},{"op":"concat","var":"b","left":"{{a}}","right":"!"}]`))
	if err != nil {
		t.Fatalf("ParseDSL: %v", err)
	}
	value, _ := program.Steps[0].Value.LiteralString()
	if value != "{{var}}" {
		t.Fatalf("template string changed during parse: %q", value)
	}
}

func TestParseInputBoundsAndTypes(t *testing.T) {
	raw := map[string]json.RawMessage{
		"s": json.RawMessage(`"hello"`),
		"n": json.RawMessage(`12.5`),
		"b": json.RawMessage(`true`),
	}
	inputs, err := ParseInput(raw)
	if err != nil {
		t.Fatalf("ParseInput: %v", err)
	}
	if inputs["s"] != "hello" || inputs["n"] != 12.5 || inputs["b"] != true {
		t.Fatalf("inputs = %#v", inputs)
	}
	if len(inputs) != 3 {
		t.Fatalf("len = %d", len(inputs))
	}

	tooMany := make(map[string]json.RawMessage, MaxInputKeys+1)
	for i := 0; i <= MaxInputKeys; i++ {
		key := "k" + string(rune('a'+i%26)) + string(rune('a'+i/26))
		tooMany[key] = json.RawMessage(`1`)
	}
	cases := []struct {
		name string
		raw  map[string]json.RawMessage
		want string
	}{
		{"too many keys", tooMany, "maximum is 32"},
		{"long string", map[string]json.RawMessage{"s": json.RawMessage(`"` + strings.Repeat("x", MaxStringBytes+1) + `"`)}, "exceeds 4096"},
		{"object value", map[string]json.RawMessage{"s": json.RawMessage(`{"a":1}`)}, "unknown reference field"},
		{"array value", map[string]json.RawMessage{"s": json.RawMessage(`[1]`)}, "must be a string"},
		{"null value", map[string]json.RawMessage{"s": json.RawMessage(`null`)}, "finite number"},
		{"input ref not literal", map[string]json.RawMessage{"s": json.RawMessage(`{"input":"other"}`)}, "literal value"},
		{"bad key", map[string]json.RawMessage{"bad-key": json.RawMessage(`1`)}, "input key"},
		{"number too large", map[string]json.RawMessage{"n": json.RawMessage(`1000000000000001`)}, "numeric range"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := ParseInput(tc.raw)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want substring %q", err, tc.want)
			}
		})
	}
}

func TestValidateInputsRequiresAllReferencedFields(t *testing.T) {
	program, err := ParseDSL([]byte(`[{"op":"set","var":"a","value":{"input":"price"}},{"op":"add","var":"b","left":{"var":"a"},"right":{"input":"tax"}}]`))
	if err != nil {
		t.Fatalf("ParseDSL: %v", err)
	}
	if err := program.ValidateInputs(map[string]InputValue{"price": 3.0, "tax": 1.0}); err != nil {
		t.Fatalf("ValidateInputs with both fields: %v", err)
	}
	err = program.ValidateInputs(map[string]InputValue{"price": 3.0})
	if err == nil || !strings.Contains(err.Error(), "missing input") {
		t.Fatalf("ValidateInputs missing field err = %v", err)
	}
}
