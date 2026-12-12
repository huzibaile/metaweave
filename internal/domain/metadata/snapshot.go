package metadata

import (
	"encoding/json"
	"fmt"
)

// Snapshot 是包发布快照的显式 DTO。快照一旦发布即视为契约，
// 字段只允许追加；解析对缺失字段取零值，对类型错误返回明确错误。
type Snapshot struct {
	Package   SnapshotPackage    `json:"package"`
	Resources []SnapshotResource `json:"resources"`
	Fields    []SnapshotField    `json:"fields"`
	Relations []SnapshotRelation `json:"relations"`
	Seeds     *ManifestSeeds     `json:"seeds,omitempty"`
}

// SnapshotPackage 是快照中的包元数据。
type SnapshotPackage struct {
	ID          string `json:"id"`
	Namespace   string `json:"namespace"`
	Name        string `json:"name"`
	Kind        string `json:"kind"`
	Description string `json:"description"`
	Version     string `json:"version"`
}

// SnapshotResource 是快照中的资源。
type SnapshotResource struct {
	ID          string `json:"id"`
	PackageID   string `json:"packageId"`
	LogicalID   string `json:"logicalId"`
	Name        string `json:"name"`
	Kind        string `json:"kind"`
	Description string `json:"description"`
	Label       string `json:"label"`
	PluralLabel string `json:"pluralLabel"`
	Deprecated  bool   `json:"deprecated,omitempty"`
}

// SnapshotField 是快照中的字段。
type SnapshotField struct {
	ID                  string `json:"id"`
	ResourceID          string `json:"resourceId"`
	LogicalID           string `json:"logicalId"`
	Name                string `json:"name"`
	Label               string `json:"label"`
	FieldType           string `json:"fieldType"`
	Required            bool   `json:"required"`
	Unique              bool   `json:"unique"`
	Indexed             bool   `json:"indexed"`
	DefaultValue        string `json:"defaultValue"`
	Formula             string `json:"formula"`
	ReferenceResourceID string `json:"referenceResourceId"`
	ReadPermission      string `json:"readPermission"`
	WritePermission     string `json:"writePermission"`
	SortOrder           int    `json:"sortOrder"`
	Deprecated          bool   `json:"deprecated,omitempty"`
}

// SnapshotRelation 是快照中的关系定义。
type SnapshotRelation struct {
	ID               string `json:"id"`
	PackageID        string `json:"packageId"`
	Name             string `json:"name"`
	SourceResourceID string `json:"sourceResourceId"`
	TargetResourceID string `json:"targetResourceId"`
	Kind             string `json:"kind"`
	OwnerField       string `json:"ownerField"`
}

// DecodeSnapshot 把数据库中的 JSONB 快照解析为显式类型。
func DecodeSnapshot(raw map[string]any) (*Snapshot, error) {
	if raw == nil {
		return nil, fmt.Errorf("snapshot is empty")
	}
	encoded, err := json.Marshal(raw)
	if err != nil {
		return nil, fmt.Errorf("encode snapshot: %w", err)
	}
	var snapshot Snapshot
	if err := json.Unmarshal(encoded, &snapshot); err != nil {
		return nil, fmt.Errorf("decode snapshot: %w", err)
	}
	return &snapshot, nil
}

// Encode 把快照 DTO 编码为 JSONB 存储使用的通用映射。
func (s *Snapshot) Encode() (map[string]any, error) {
	encoded, err := json.Marshal(s)
	if err != nil {
		return nil, fmt.Errorf("encode snapshot: %w", err)
	}
	var out map[string]any
	if err := json.Unmarshal(encoded, &out); err != nil {
		return nil, fmt.Errorf("decode snapshot map: %w", err)
	}
	return out, nil
}

// Resource 按逻辑 ID 查找资源。
func (s *Snapshot) Resource(logicalID string) (*SnapshotResource, bool) {
	for i := range s.Resources {
		if s.Resources[i].LogicalID == logicalID {
			return &s.Resources[i], true
		}
	}
	return nil, false
}

// ResourceByID 按物理 ID 查找资源。
func (s *Snapshot) ResourceByID(id string) (*SnapshotResource, bool) {
	for i := range s.Resources {
		if s.Resources[i].ID == id {
			return &s.Resources[i], true
		}
	}
	return nil, false
}

// FieldsFor 返回属于指定资源的字段。
func (s *Snapshot) FieldsFor(resourceID string) []SnapshotField {
	var fields []SnapshotField
	for _, field := range s.Fields {
		if field.ResourceID == resourceID {
			fields = append(fields, field)
		}
	}
	return fields
}

// Field 把快照字段转换为领域字段。
func (f SnapshotField) Field() Field {
	return Field{
		ID:                  f.ID,
		ResourceID:          f.ResourceID,
		LogicalID:           f.LogicalID,
		Name:                f.Name,
		Label:               f.Label,
		FieldType:           FieldType(f.FieldType),
		Required:            f.Required,
		Unique:              f.Unique,
		Indexed:             f.Indexed,
		DefaultValue:        f.DefaultValue,
		Formula:             f.Formula,
		ReferenceResourceID: f.ReferenceResourceID,
		ReadPermission:      f.ReadPermission,
		WritePermission:     f.WritePermission,
		SortOrder:           f.SortOrder,
		Deprecated:          f.Deprecated,
	}
}
