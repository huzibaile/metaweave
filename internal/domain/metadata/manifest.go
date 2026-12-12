package metadata

import (
	"crypto/ed25519"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	pathpkg "path"
	"strings"

	"github.com/huzibaile/metaweave/internal/platform/semver"
)

// ManifestAPIVersion 是本构建唯一接受的 manifest apiVersion。
const ManifestAPIVersion = "metaweave/v1alpha1"

// ManifestKind 是本构建唯一接受的 manifest kind。
const ManifestKind = "PackageManifest"

// Manifest 描述可安装的包制品（ADR-024）。它是包的
// 单文件 JSON 形式：身份、版本、依赖以及
// 包随附的元数据对象。
type Manifest struct {
	APIVersion    string                `json:"apiVersion"`
	Kind          string                `json:"kind"`
	Namespace     string                `json:"namespace"`
	Name          string                `json:"name"`
	PackageKind   PackageKind           `json:"packageKind"`
	Version       string                `json:"version"`
	Description   string                `json:"description,omitempty"`
	Dependencies  []ManifestDependency  `json:"dependencies,omitempty"`
	Resources     []ManifestResource    `json:"resources,omitempty"`
	Relations     []ManifestRelation    `json:"relations,omitempty"`
	Seeds         *ManifestSeeds        `json:"seeds,omitempty"`
	Compatibility ManifestCompatibility `json:"compatibility,omitempty"`

	// 弃用与删除声明（ADR-042）。删除必须先在上一发布版本中
	// 标记弃用，升级时才允许从清单中移除；带数据的删除默认
	// 被拒绝，除非 PurgeRemovedData 明确要求清空。
	DeprecatedResources []string `json:"deprecatedResources,omitempty"`
	DeprecatedFields    []string `json:"deprecatedFields,omitempty"`
	RemovedResources    []string `json:"removedResources,omitempty"`
	RemovedFields       []string `json:"removedFields,omitempty"`
	PurgeRemovedData    bool     `json:"purgeRemovedData,omitempty"`

	// Signature 是可选的清单签名（ADR-043）。签名覆盖
	// 去掉本字段后的规范化 JSON；安装端按配置的信任
	// 公钥验证，未配置信任时拒绝已签名包。
	Signature *ManifestSignature `json:"signature,omitempty"`

	// Assets 是 ZIP 目录制品中 assets/** 的声明摘要（ADR-045）。
	// 清单签名覆盖该声明，安装端要求实际资产与声明逐项一致。
	Assets []ManifestAsset `json:"assets,omitempty"`
}

// ManifestAsset 是目录制品中单个资产的路径与内容摘要。
type ManifestAsset struct {
	Path   string `json:"path"`
	SHA256 string `json:"sha256"`
}

// ManifestSignature 是 Ed25519 清单签名。
type ManifestSignature struct {
	// Algorithm 固定为 ed25519。
	Algorithm string `json:"algorithm"`
	// KeyID 是安装端信任公钥表中的键 ID。
	KeyID string `json:"keyId"`
	// Value 是原始签名的标准 Base64。
	Value string `json:"value"`
}

// CanonicalBytes 返回去掉签名后的规范化 JSON，作为
// 签名与摘要的单一输入。结构体字段顺序固定，因此
// 同一清单的字节表示稳定。
func (m *Manifest) CanonicalBytes() ([]byte, error) {
	clone := *m
	clone.Signature = nil
	return json.Marshal(&clone)
}

// Sign 用 Ed25519 私钥为清单写入签名，覆盖去掉签名后的
// 规范化 JSON。
func (m *Manifest) Sign(keyID string, priv ed25519.PrivateKey) error {
	if len(priv) != ed25519.PrivateKeySize {
		return fmt.Errorf("ed25519 private key must be %d bytes", ed25519.PrivateKeySize)
	}
	if strings.TrimSpace(keyID) == "" {
		return fmt.Errorf("signature keyId is required")
	}
	m.Signature = nil
	payload, err := m.CanonicalBytes()
	if err != nil {
		return err
	}
	m.Signature = &ManifestSignature{
		Algorithm: "ed25519",
		KeyID:     keyID,
		Value:     base64.StdEncoding.EncodeToString(ed25519.Sign(priv, payload)),
	}
	return nil
}

// validateSignature 只做结构校验；密码学验证需要信任
// 公钥，由安装服务完成。
func (m *Manifest) validateSignature() error {
	if m.Signature == nil {
		return nil
	}
	sig := m.Signature
	if sig.Algorithm != "ed25519" {
		return fmt.Errorf("signature.algorithm must be %q", "ed25519")
	}
	if strings.TrimSpace(sig.KeyID) == "" {
		return fmt.Errorf("signature.keyId is required")
	}
	raw, err := base64.StdEncoding.DecodeString(sig.Value)
	if err != nil {
		return fmt.Errorf("signature.value must be standard base64: %v", err)
	}
	if len(raw) != 64 {
		return fmt.Errorf("signature.value must be a 64-byte ed25519 signature")
	}
	return nil
}

// ManifestDependency 将上游包固定到某个 semver 范围。
type ManifestDependency struct {
	Namespace string `json:"namespace"`
	Range     string `json:"range"`
}

// ManifestResource 声明包随附的一个资源。
type ManifestResource struct {
	LogicalID   string          `json:"logicalId"`
	Name        string          `json:"name"`
	Kind        ResourceKind    `json:"kind"`
	Label       string          `json:"label,omitempty"`
	PluralLabel string          `json:"pluralLabel,omitempty"`
	Description string          `json:"description,omitempty"`
	Fields      []ManifestField `json:"fields"`
}

// ManifestField 声明 manifest 资源的一个字段。
type ManifestField struct {
	LogicalID    string    `json:"logicalId"`
	Name         string    `json:"name"`
	Label        string    `json:"label,omitempty"`
	Type         FieldType `json:"type"`
	Required     bool      `json:"required,omitempty"`
	Unique       bool      `json:"unique,omitempty"`
	Indexed      bool      `json:"indexed,omitempty"`
	DefaultValue string    `json:"defaultValue,omitempty"`
	Formula      string    `json:"formula,omitempty"`
	Reference    string    `json:"reference,omitempty"`
	SortOrder    int       `json:"sortOrder,omitempty"`
	Deprecated   bool      `json:"deprecated,omitempty"`
}

// ManifestRelation 声明两个资源之间的关联。对于
// master_detail 关系，OwnerField 指定目标（明细）资源上
// 反向指向源（主）资源的必需引用字段。
type ManifestRelation struct {
	Name       string       `json:"name"`
	Source     string       `json:"source"`
	Target     string       `json:"target"`
	Kind       RelationKind `json:"kind"`
	OwnerField string       `json:"ownerField,omitempty"`
}

// ManifestCompatibility 声明包构建时所针对的平台契约版本；
// 保留用于前向兼容性检查。
type ManifestCompatibility struct {
	MetadataSchema  string `json:"metadataSchema,omitempty"`
	FormulaLanguage string `json:"formulaLanguage,omitempty"`
}

// Validate 检查 manifest 的内部一致性：外层结构、身份、
// 标识符规则、重复项以及 manifest 内部引用解析。
// 对已安装包的依赖可满足性和升级冲突
// 由安装服务检查，而非此处。
func (m *Manifest) Validate() error {
	if m.APIVersion != ManifestAPIVersion {
		return fmt.Errorf("apiVersion must be %q", ManifestAPIVersion)
	}
	if m.Kind != ManifestKind {
		return fmt.Errorf("kind must be %q", ManifestKind)
	}
	if err := ValidateIdentifier("namespace", m.Namespace); err != nil {
		return err
	}
	if strings.TrimSpace(m.Name) == "" {
		return fmt.Errorf("name is required")
	}
	if !m.PackageKind.Valid() {
		return fmt.Errorf("unsupported packageKind %q", m.PackageKind)
	}
	if m.PackageKind == PackageKindKernel {
		return fmt.Errorf("kernel packages cannot be installed from a manifest")
	}
	if m.PackageKind == PackageKindCustomerExtension && !strings.HasPrefix(m.Namespace, "x_") {
		return fmt.Errorf("customer_extension namespace %q must use the x_ prefix", m.Namespace)
	}
	if _, err := semver.Parse(m.Version); err != nil {
		return fmt.Errorf("version: %v", err)
	}

	if err := m.validateSignature(); err != nil {
		return err
	}

	depSeen := make(map[string]struct{})
	for i, d := range m.Dependencies {
		path := fmt.Sprintf("dependencies[%d]", i)
		if err := ValidateIdentifier(path+".namespace", d.Namespace); err != nil {
			return err
		}
		if d.Namespace == m.Namespace {
			return fmt.Errorf("%s: a package cannot depend on itself", path)
		}
		if _, dup := depSeen[d.Namespace]; dup {
			return fmt.Errorf("%s: duplicate dependency %q", path, d.Namespace)
		}
		depSeen[d.Namespace] = struct{}{}
		if _, err := semver.ParseRange(d.Range); err != nil {
			return fmt.Errorf("%s.range: %v", path, err)
		}
	}

	assetPaths := make(map[string]struct{}, len(m.Assets))
	for i, asset := range m.Assets {
		path := fmt.Sprintf("assets[%d]", i)
		if strings.TrimSpace(asset.Path) == "" {
			return fmt.Errorf("%s.path is required", path)
		}
		if clean := pathpkg.Clean(asset.Path); clean != asset.Path || strings.HasPrefix(asset.Path, "../") || strings.HasPrefix(asset.Path, "/") || strings.Contains(asset.Path, `\`) {
			return fmt.Errorf("%s.path %q is not a normalized relative path", path, asset.Path)
		}
		if !strings.HasPrefix(asset.Path, "assets/") {
			return fmt.Errorf("%s.path %q must be under assets/", path, asset.Path)
		}
		if len(asset.SHA256) != 64 || strings.ToLower(asset.SHA256) != asset.SHA256 {
			return fmt.Errorf("%s.sha256 must be 64 lowercase hex characters", path)
		}
		if _, err := hex.DecodeString(asset.SHA256); err != nil {
			return fmt.Errorf("%s.sha256: %v", path, err)
		}
		if _, dup := assetPaths[asset.Path]; dup {
			return fmt.Errorf("%s: duplicate asset path %q", path, asset.Path)
		}
		assetPaths[asset.Path] = struct{}{}
	}

	resourceIDs := make(map[string]struct{})
	for i, r := range m.Resources {
		path := fmt.Sprintf("resources[%d]", i)
		if err := ValidateIdentifier(path+".logicalId", r.LogicalID); err != nil {
			return err
		}
		if _, dup := resourceIDs[r.LogicalID]; dup {
			return fmt.Errorf("%s: duplicate resource logicalId %q", path, r.LogicalID)
		}
		resourceIDs[r.LogicalID] = struct{}{}
		if strings.TrimSpace(r.Name) == "" {
			return fmt.Errorf("%s.name is required", path)
		}
		if !r.Kind.Valid() {
			return fmt.Errorf("%s: unsupported kind %q", path, r.Kind)
		}
		if err := validateManifestFields(path, r); err != nil {
			return err
		}
	}

	relationNames := make(map[string]struct{})
	masterOwner := make(map[string]string)
	for i, rel := range m.Relations {
		path := fmt.Sprintf("relations[%d]", i)
		if strings.TrimSpace(rel.Name) == "" {
			return fmt.Errorf("%s.name is required", path)
		}
		if _, dup := relationNames[rel.Name]; dup {
			return fmt.Errorf("%s: duplicate relation name %q", path, rel.Name)
		}
		relationNames[rel.Name] = struct{}{}
		if !rel.Kind.Valid() {
			return fmt.Errorf("%s: unsupported kind %q", path, rel.Kind)
		}
		if _, ok := resourceIDs[rel.Source]; !ok {
			return fmt.Errorf("%s.source %q is not a resource of this package", path, rel.Source)
		}
		if _, ok := resourceIDs[rel.Target]; !ok {
			return fmt.Errorf("%s.target %q is not a resource of this package", path, rel.Target)
		}
		if rel.Source == rel.Target && rel.Kind != RelationKindSelf {
			return fmt.Errorf("%s: source and target must differ", path)
		}
		if rel.Kind == RelationKindMasterDetail {
			if err := validateMasterDetailRelation(path, rel, resourceIDsIndex(m.Resources)); err != nil {
				return err
			}
			ownerKey := rel.Source + "/" + rel.OwnerField
			if prev, dup := masterOwner[ownerKey]; dup {
				return fmt.Errorf("%s: owner field %q already bound by relation %q", path, rel.OwnerField, prev)
			}
			masterOwner[ownerKey] = rel.Name
		} else if strings.TrimSpace(rel.OwnerField) != "" {
			return fmt.Errorf("%s: only master_detail relations may define an ownerField", path)
		}
	}
	if err := validateLifecycleDeclarations(m, resourceIDs); err != nil {
		return err
	}
	return validateManifestSeeds(m.Seeds, resourceIDs)
}

// validateLifecycleDeclarations 检查弃用/删除声明：
// 引用必须有效、不得重复、不得同时声明弃用与删除，
// 且被删除项不能再出现在清单中。
func validateLifecycleDeclarations(m *Manifest, resourceIDs map[string]struct{}) error {
	fields := make(map[string]map[string]struct{}, len(m.Resources))
	for _, r := range m.Resources {
		set := make(map[string]struct{}, len(r.Fields))
		for _, f := range r.Fields {
			set[f.LogicalID] = struct{}{}
		}
		fields[r.LogicalID] = set
	}
	deprecatedResources := make(map[string]struct{}, len(m.DeprecatedResources))
	for i, id := range m.DeprecatedResources {
		if err := ValidateIdentifier(fmt.Sprintf("deprecatedResources[%d]", i), id); err != nil {
			return err
		}
		if _, ok := resourceIDs[id]; !ok {
			return fmt.Errorf("deprecatedResources[%d] %q is not a resource of this package", i, id)
		}
		if _, dup := deprecatedResources[id]; dup {
			return fmt.Errorf("deprecatedResources[%d]: duplicate resource %q", i, id)
		}
		deprecatedResources[id] = struct{}{}
	}
	deprecatedFields := make(map[string]struct{}, len(m.DeprecatedFields))
	for i, path := range m.DeprecatedFields {
		resource, field, err := SplitFieldPath(path)
		if err != nil {
			return fmt.Errorf("deprecatedFields[%d]: %v", i, err)
		}
		set, ok := fields[resource]
		if !ok {
			return fmt.Errorf("deprecatedFields[%d] %q: resource is not in this package", i, path)
		}
		if _, ok := set[field]; !ok {
			return fmt.Errorf("deprecatedFields[%d] %q: field is not in this package", i, path)
		}
		if _, dup := deprecatedFields[path]; dup {
			return fmt.Errorf("deprecatedFields[%d]: duplicate field %q", i, path)
		}
		deprecatedFields[path] = struct{}{}
	}
	removed := make(map[string]struct{}, len(m.RemovedResources))
	for i, id := range m.RemovedResources {
		if err := ValidateIdentifier(fmt.Sprintf("removedResources[%d]", i), id); err != nil {
			return err
		}
		if _, ok := resourceIDs[id]; ok {
			return fmt.Errorf("removedResources[%d] %q is still declared in resources", i, id)
		}
		if _, dup := removed[id]; dup {
			return fmt.Errorf("removedResources[%d]: duplicate resource %q", i, id)
		}
		if _, both := deprecatedResources[id]; both {
			return fmt.Errorf("removedResources[%d] %q cannot be both deprecated and removed", i, id)
		}
		removed[id] = struct{}{}
	}
	removedFields := make(map[string]struct{}, len(m.RemovedFields))
	for i, path := range m.RemovedFields {
		resource, field, err := SplitFieldPath(path)
		if err != nil {
			return fmt.Errorf("removedFields[%d]: %v", i, err)
		}
		if set, ok := fields[resource]; ok {
			if _, present := set[field]; present {
				return fmt.Errorf("removedFields[%d] %q is still declared in resources", i, path)
			}
		}
		if _, dup := removedFields[path]; dup {
			return fmt.Errorf("removedFields[%d]: duplicate field %q", i, path)
		}
		if _, both := deprecatedFields[path]; both {
			return fmt.Errorf("removedFields[%d] %q cannot be both deprecated and removed", i, path)
		}
		if _, gone := removed[resource]; gone {
			return fmt.Errorf("removedFields[%d] %q: resource is already removed", i, path)
		}
		removedFields[path] = struct{}{}
	}
	return nil
}

// SplitFieldPath 解析 "resource.field" 形式的字段引用。
func SplitFieldPath(path string) (string, string, error) {
	parts := strings.Split(path, ".")
	if len(parts) != 2 {
		return "", "", fmt.Errorf("field reference %q must be resource.field", path)
	}
	if err := ValidateIdentifier("resource", parts[0]); err != nil {
		return "", "", err
	}
	if err := ValidateIdentifier("field", parts[1]); err != nil {
		return "", "", err
	}
	return parts[0], parts[1], nil
}

// validateMasterDetailRelation 检查 master_detail 关系指定的
// 所有者字段存在于明细资源上，并且是指回主资源的
// 必需引用。
func validateMasterDetailRelation(path string, rel ManifestRelation, resources map[string]ManifestResource) error {
	if strings.TrimSpace(rel.OwnerField) == "" {
		return fmt.Errorf("%s: master_detail relations require an ownerField", path)
	}
	target, ok := resources[rel.Target]
	if !ok {
		return fmt.Errorf("%s.target %q is not a resource of this package", path, rel.Target)
	}
	var owner *ManifestField
	for i := range target.Fields {
		if target.Fields[i].LogicalID == rel.OwnerField {
			owner = &target.Fields[i]
			break
		}
	}
	if owner == nil {
		return fmt.Errorf("%s.ownerField %q is not a field of resource %q", path, rel.OwnerField, rel.Target)
	}
	if owner.Type != FieldTypeReference {
		return fmt.Errorf("%s.ownerField %q must be a reference field", path, rel.OwnerField)
	}
	if !owner.Required {
		return fmt.Errorf("%s.ownerField %q must be required", path, rel.OwnerField)
	}
	if owner.Reference != rel.Source {
		return fmt.Errorf("%s.ownerField %q must reference resource %q", path, rel.OwnerField, rel.Source)
	}
	return nil
}

// resourceIDsIndex 返回按逻辑 ID 索引的 manifest 资源。
func resourceIDsIndex(resources []ManifestResource) map[string]ManifestResource {
	index := make(map[string]ManifestResource, len(resources))
	for _, r := range resources {
		index[r.LogicalID] = r
	}
	return index
}

// validateManifestFields 检查一个资源字段的身份、类型
// 以及资源内的公式/引用目标。
func validateManifestFields(path string, r ManifestResource) error {
	seen := make(map[string]struct{})
	for i, f := range r.Fields {
		fp := fmt.Sprintf("%s.fields[%d]", path, i)
		if err := ValidateIdentifier(fp+".logicalId", f.LogicalID); err != nil {
			return err
		}
		if _, dup := seen[f.LogicalID]; dup {
			return fmt.Errorf("%s: duplicate field logicalId %q", fp, f.LogicalID)
		}
		seen[f.LogicalID] = struct{}{}
		if strings.TrimSpace(f.Name) == "" {
			return fmt.Errorf("%s.name is required", fp)
		}
		if !f.Type.Valid() {
			return fmt.Errorf("%s: unsupported type %q", fp, f.Type)
		}
		if f.Type == FieldTypeFormula && strings.TrimSpace(f.Formula) == "" {
			return fmt.Errorf("%s: formula fields require an expression", fp)
		}
		if f.Type != FieldTypeFormula && strings.TrimSpace(f.Formula) != "" {
			return fmt.Errorf("%s: only formula fields may define an expression", fp)
		}
		if f.Type == FieldTypeReference && strings.TrimSpace(f.Reference) == "" {
			return fmt.Errorf("%s: reference fields require a reference target", fp)
		}
		if f.Type != FieldTypeReference && f.Reference != "" {
			return fmt.Errorf("%s: only reference fields may define a reference target", fp)
		}
	}
	return nil
}
