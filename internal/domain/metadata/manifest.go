package metadata

import (
	"fmt"
	"strings"

	"metaweave/internal/platform/semver"
)

// ManifestAPIVersion is the only manifest apiVersion this build accepts.
const ManifestAPIVersion = "metaweave/v1alpha1"

// ManifestKind is the only manifest kind this build accepts.
const ManifestKind = "PackageManifest"

// Manifest describes an installable package artifact (ADR-024). It is the
// single-file JSON form of a package: identity, version, dependencies and
// the metadata objects the package ships.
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
	Compatibility ManifestCompatibility `json:"compatibility,omitempty"`
}

// ManifestDependency pins one upstream package to a semver range.
type ManifestDependency struct {
	Namespace string `json:"namespace"`
	Range     string `json:"range"`
}

// ManifestResource declares one resource shipped by the package.
type ManifestResource struct {
	LogicalID   string          `json:"logicalId"`
	Name        string          `json:"name"`
	Kind        ResourceKind    `json:"kind"`
	Label       string          `json:"label,omitempty"`
	PluralLabel string          `json:"pluralLabel,omitempty"`
	Description string          `json:"description,omitempty"`
	Fields      []ManifestField `json:"fields"`
}

// ManifestField declares one field of a manifest resource.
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
}

// ManifestRelation declares an association between two resources.
type ManifestRelation struct {
	Name   string `json:"name"`
	Source string `json:"source"`
	Target string `json:"target"`
	Kind   string `json:"kind"`
}

// ManifestCompatibility declares the platform contract versions the package
// was built against; reserved for forward compatibility checks.
type ManifestCompatibility struct {
	MetadataSchema  string `json:"metadataSchema,omitempty"`
	FormulaLanguage string `json:"formulaLanguage,omitempty"`
}

// Validate checks the manifest's internal consistency: envelope, identity,
// identifier rules, duplicates and intra-manifest reference resolution.
// Dependency satisfiability and upgrade conflicts against installed packages
// are checked by the install service, not here.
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
	for i, rel := range m.Relations {
		path := fmt.Sprintf("relations[%d]", i)
		if strings.TrimSpace(rel.Name) == "" {
			return fmt.Errorf("%s.name is required", path)
		}
		if _, dup := relationNames[rel.Name]; dup {
			return fmt.Errorf("%s: duplicate relation name %q", path, rel.Name)
		}
		relationNames[rel.Name] = struct{}{}
		if strings.TrimSpace(rel.Kind) == "" {
			return fmt.Errorf("%s.kind is required", path)
		}
		if _, ok := resourceIDs[rel.Source]; !ok {
			return fmt.Errorf("%s.source %q is not a resource of this package", path, rel.Source)
		}
		if _, ok := resourceIDs[rel.Target]; !ok {
			return fmt.Errorf("%s.target %q is not a resource of this package", path, rel.Target)
		}
	}
	return nil
}

// validateManifestFields checks one resource's fields for identity, typing
// and intra-resource formula/reference targets.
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
