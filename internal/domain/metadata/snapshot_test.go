package metadata

import (
	"strings"
	"testing"
)

func TestSnapshotDecodeAcceptsJSONBShape(t *testing.T) {
	raw := map[string]any{
		"package":   map[string]any{"id": "p1", "namespace": "sales", "name": "Sales", "kind": "industry", "version": "1.0.0"},
		"resources": []any{map[string]any{"id": "r1", "packageId": "p1", "logicalId": "order", "name": "Order", "kind": "entity"}},
		"fields": []any{map[string]any{
			"id": "f1", "resourceId": "r1", "logicalId": "amount", "name": "Amount", "fieldType": "decimal",
			"required": true, "unique": false, "indexed": true, "sortOrder": float64(3),
			"defaultValue": "0", "readPermission": "amount.read", "writePermission": "amount.write",
		}},
		"relations": []any{},
	}
	snapshot, err := DecodeSnapshot(raw)
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	if snapshot.Package.Namespace != "sales" || len(snapshot.Resources) != 1 || len(snapshot.Fields) != 1 {
		t.Fatalf("unexpected snapshot: %+v", snapshot)
	}
	field := snapshot.Fields[0].Field()
	if field.FieldType != FieldTypeDecimal || !field.Required || field.SortOrder != 3 || field.ReadPermission != "amount.read" {
		t.Fatalf("unexpected field: %+v", field)
	}
	res, ok := snapshot.Resource("order")
	if !ok || res.ID != "r1" {
		t.Fatalf("resource lookup failed: %+v %v", res, ok)
	}
}

func TestSnapshotDecodeRejectsTypeErrors(t *testing.T) {
	raw := map[string]any{
		"resources": []any{map[string]any{"id": "r1", "logicalId": "order"}},
		"fields":    []any{map[string]any{"id": "f1", "resourceId": "r1", "required": "yes"}},
	}
	if _, err := DecodeSnapshot(raw); err == nil || !strings.Contains(err.Error(), "decode snapshot") {
		t.Fatalf("expected decode error, got %v", err)
	}
}

func TestSnapshotDecodeToleratesOldAndUnknownFields(t *testing.T) {
	raw := map[string]any{
		"package":   map[string]any{"id": "p1", "namespace": "sales", "name": "Sales"},
		"resources": []any{map[string]any{"id": "r1", "logicalId": "order"}},
		"fields":    []any{map[string]any{"id": "f1", "resourceId": "r1", "legacyFlag": true}},
		"unknown":   "ignored",
	}
	snapshot, err := DecodeSnapshot(raw)
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	if snapshot.Package.Version != "" || snapshot.Fields[0].Required || snapshot.Seeds != nil {
		t.Fatalf("expected zero values for missing fields, got %+v", snapshot)
	}
}

func TestSnapshotEncodeRoundTrip(t *testing.T) {
	snapshot := &Snapshot{
		Package:   SnapshotPackage{ID: "p1", Namespace: "sales", Name: "Sales", Kind: "industry", Version: "1.0.0"},
		Resources: []SnapshotResource{{ID: "r1", PackageID: "p1", LogicalID: "order", Name: "Order", Kind: "entity"}},
		Fields:    []SnapshotField{{ID: "f1", ResourceID: "r1", LogicalID: "amount", FieldType: "decimal", SortOrder: 2}},
	}
	encoded, err := snapshot.Encode()
	if err != nil {
		t.Fatalf("encode: %v", err)
	}
	if _, ok := encoded["seeds"]; ok {
		t.Fatalf("seeds should be omitted when empty: %#v", encoded)
	}
	decoded, err := DecodeSnapshot(encoded)
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	if decoded.Fields[0].LogicalID != "amount" || decoded.Fields[0].SortOrder != 2 {
		t.Fatalf("round trip mismatch: %+v", decoded)
	}
}
