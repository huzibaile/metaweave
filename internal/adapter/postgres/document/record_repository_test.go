package document

import (
	"encoding/json"
	"testing"
)

func TestUnmarshalDataPreservesDecimalPrecision(t *testing.T) {
	const precise = "0.139506171583950617157"
	raw := []byte(`{"count":2,"big":9007199254740993,"amount":` + precise + `}`)
	data, err := unmarshalData(raw)
	if err != nil {
		t.Fatalf("unmarshal data: %v", err)
	}
	if got, ok := data["count"].(int64); !ok || got != 2 {
		t.Fatalf("integer should decode as int64, got %T %v", data["count"], data["count"])
	}
	if got, ok := data["big"].(int64); !ok || got != 9007199254740993 {
		t.Fatalf("large integer should stay exact int64, got %T %v", data["big"], data["big"])
	}
	number, ok := data["amount"].(json.Number)
	if !ok {
		t.Fatalf("decimal should remain json.Number, got %T %v", data["amount"], data["amount"])
	}
	if number.String() != precise {
		t.Fatalf("decimal literal changed: got %q want %q", number.String(), precise)
	}
	encoded, err := json.Marshal(data)
	if err != nil {
		t.Fatalf("marshal data: %v", err)
	}
	const wantJSON = `{"amount":0.139506171583950617157,"big":9007199254740993,"count":2}`
	if string(encoded) != wantJSON {
		t.Fatalf("round trip changed payload: got %s want %s", encoded, wantJSON)
	}
}
