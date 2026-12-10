package metadata

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"metaweave/internal/domain/audit"
	domain "metaweave/internal/domain/metadata"
	"metaweave/internal/platform/dbtx"
	"metaweave/internal/platform/id"
	"metaweave/internal/platform/semver"
)

// Install lifecycle errors.
var (
	// ErrPackageDisabled reports an operation on a deactivated package.
	ErrPackageDisabled = errors.New("package is disabled")
	// ErrInstallConflict reports an install or upgrade that violates package
	// identity, version or expand-only rules.
	ErrInstallConflict = errors.New("package install conflict")
	// ErrDependencyNotSatisfied reports a missing, disabled or out-of-range
	// package dependency.
	ErrDependencyNotSatisfied = errors.New("package dependency not satisfied")
)

// InstallPackage installs or upgrades a package from a manifest document
// (ADR-024). The manifest is validated, dependencies resolved and, for an
// already installed package, the expand-only upgrade rules enforced against
// the currently published revision. Reinstalling the same version with an
// identical manifest is an idempotent no-op; the same version with different
// content is a conflict. Staging rows, the new revision, the publish pointer,
// the physical schema and the install journal entry commit in one
// transaction; the journal records a failed entry for every rejected attempt.
func (s *Service) InstallPackage(ctx context.Context, raw []byte, actor string) (*domain.InstallRecord, error) {
	var m domain.Manifest
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil, fmt.Errorf("%w: manifest is not valid JSON: %v", ErrInvalidInput, err)
	}
	if err := m.Validate(); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidInput, err)
	}
	digest, err := manifestDigest(&m)
	if err != nil {
		return nil, fmt.Errorf("digest manifest: %w", err)
	}

	// Ensure the package row exists up front so every rejected attempt can be
	// journaled against it.
	pkg, existed, err := s.ensurePackageRow(ctx, &m)
	if err != nil {
		return nil, err
	}

	op := domain.InstallOpInstall
	fromVersion := ""
	if existed && pkg.Version != "" {
		op = domain.InstallOpUpgrade
		fromVersion = pkg.Version
	}
	fail := func(err error) (*domain.InstallRecord, error) {
		s.recordInstallFailure(ctx, pkg, op, fromVersion, m.Version, err)
		return nil, err
	}

	if err := s.checkDependencies(ctx, m.Dependencies); err != nil {
		return fail(err)
	}

	if existed && fromVersion != "" {
		// Identity and expand-only rules only bind packages that have been
		// published before; a draft row left by a failed first install may be
		// retried with a corrected manifest.
		if pkg.Kind != m.PackageKind {
			return fail(fmt.Errorf("%w: package %q kind %q cannot change to %q",
				ErrInstallConflict, m.Namespace, pkg.Kind, m.PackageKind))
		}
		c, err := compareVersions(m.Version, fromVersion)
		if err != nil {
			return fail(fmt.Errorf("%w: %v", ErrInvalidInput, err))
		}
		if c < 0 {
			return fail(fmt.Errorf("%w: package %q cannot downgrade from %s to %s",
				ErrInstallConflict, m.Namespace, fromVersion, m.Version))
		}
		if c == 0 {
			return s.resolveSameVersion(ctx, pkg, &m, digest, op, actor)
		}
		if err := s.checkExpandOnly(ctx, pkg.ID, &m); err != nil {
			return fail(err)
		}
	}

	rec, err := s.applyManifest(ctx, &m, pkg, digest, op, fromVersion, actor)
	if err != nil {
		return fail(err)
	}
	return rec, nil
}

// ensurePackageRow returns the package row for the manifest namespace,
// creating an unpublished draft row on first install. The boolean reports
// whether the row already existed.
func (s *Service) ensurePackageRow(ctx context.Context, m *domain.Manifest) (*domain.Package, bool, error) {
	pkg, err := s.repo.GetPackageByNamespace(ctx, m.Namespace)
	if err != nil {
		return nil, false, err
	}
	if pkg != nil {
		return pkg, true, nil
	}
	now := s.now()
	pkg = &domain.Package{
		ID:          id.New(),
		Namespace:   m.Namespace,
		Name:        m.Name,
		Kind:        m.PackageKind,
		Description: m.Description,
		CreatedAt:   now,
		UpdatedAt:   now,
	}
	if err := s.repo.CreatePackage(ctx, pkg); err != nil {
		if errors.Is(err, domain.ErrAlreadyExists) {
			// Lost a creation race; re-read.
			pkg, err = s.repo.GetPackageByNamespace(ctx, m.Namespace)
			if err == nil && pkg != nil {
				return pkg, true, nil
			}
		}
		return nil, false, err
	}
	return pkg, false, nil
}

// resolveSameVersion handles a manifest whose version equals the installed
// version: identical content is an idempotent no-op success, different
// content is a conflict.
func (s *Service) resolveSameVersion(ctx context.Context, pkg *domain.Package, m *domain.Manifest, digest string, op domain.InstallOperation, actor string) (*domain.InstallRecord, error) {
	pub, err := s.repo.GetPublishedRevision(ctx, pkg.ID)
	if err != nil {
		return nil, err
	}
	if pub != nil {
		rev, err := s.repo.GetRevision(ctx, pub.RevisionID)
		if err != nil {
			return nil, err
		}
		if rev != nil && rev.ManifestDigest != "" && rev.ManifestDigest == digest {
			rec := domain.InstallRecord{
				ID:          id.New(),
				PackageID:   pkg.ID,
				Operation:   op,
				FromVersion: pkg.Version,
				ToVersion:   m.Version,
				RevisionID:  pub.RevisionID,
				Outcome:     domain.InstallOutcomeSuccess,
				Message:     "manifest unchanged; no-op",
				CreatedAt:   s.now(),
			}
			if err := s.repo.CreateInstallRecord(ctx, &rec); err != nil {
				return nil, err
			}
			return &rec, nil
		}
	}
	conflict := fmt.Errorf("%w: package %q is already at version %s with different content",
		ErrInstallConflict, m.Namespace, pkg.Version)
	s.recordInstallFailure(ctx, pkg, op, pkg.Version, m.Version, conflict)
	return nil, conflict
}

// DeactivatePackage disables a package without deleting data; runtime access
// to its resources fails closed until reactivation.
func (s *Service) DeactivatePackage(ctx context.Context, namespace, actor string) (*domain.InstallRecord, error) {
	pkg, err := s.mustGetPackage(ctx, namespace)
	if err != nil {
		return nil, err
	}
	if pkg.DisabledAt != nil {
		return nil, fmt.Errorf("%w: package %q is already disabled", ErrInstallConflict, namespace)
	}
	return s.setPackageDisabled(ctx, pkg, true, actor)
}

// ReactivatePackage re-enables a previously deactivated package.
func (s *Service) ReactivatePackage(ctx context.Context, namespace, actor string) (*domain.InstallRecord, error) {
	pkg, err := s.mustGetPackage(ctx, namespace)
	if err != nil {
		return nil, err
	}
	if pkg.DisabledAt == nil {
		return nil, fmt.Errorf("%w: package %q is not disabled", ErrInstallConflict, namespace)
	}
	return s.setPackageDisabled(ctx, pkg, false, actor)
}

// RollbackPackage republishes an earlier revision of the package. The rolled
// forward revision stays in history; rolling back again or reinstalling a
// newer manifest restores it.
func (s *Service) RollbackPackage(ctx context.Context, namespace, revisionID, actor string) (*domain.InstallRecord, error) {
	pkg, err := s.mustGetPackage(ctx, namespace)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(revisionID) == "" {
		return nil, fmt.Errorf("%w: revisionId is required", ErrInvalidInput)
	}
	rev, err := s.repo.GetRevision(ctx, revisionID)
	if err != nil {
		return nil, err
	}
	if rev == nil || rev.PackageID != pkg.ID {
		return nil, fmt.Errorf("%w: revision %q does not belong to package %q", ErrNotFound, revisionID, namespace)
	}
	if pub, err := s.repo.GetPublishedRevision(ctx, pkg.ID); err != nil {
		return nil, err
	} else if pub != nil && pub.RevisionID == revisionID {
		return nil, fmt.Errorf("%w: revision %q is already published", ErrInstallConflict, revisionID)
	}

	rec := domain.InstallRecord{
		ID:          id.New(),
		PackageID:   pkg.ID,
		Operation:   domain.InstallOpRollback,
		FromVersion: pkg.Version,
		ToVersion:   rev.Version,
		RevisionID:  rev.ID,
		Outcome:     domain.InstallOutcomeSuccess,
		CreatedAt:   s.now(),
	}
	err = dbtx.RunInTxOn(ctx, s.repo, func(ctx context.Context) error {
		pr := domain.PublishRecord{
			ID:          id.New(),
			PackageID:   pkg.ID,
			RevisionID:  rev.ID,
			Version:     rev.Version,
			PublishedAt: s.now(),
			PublishedBy: actor,
		}
		if err := s.repo.CreatePublishRecord(ctx, &pr); err != nil {
			return err
		}
		pkg.Version = rev.Version
		pkg.UpdatedAt = s.now()
		if err := s.repo.UpdatePackage(ctx, pkg); err != nil {
			return err
		}
		if err := s.syncSnapshotSeeds(ctx, rev, actor); err != nil {
			return err
		}
		return s.repo.CreateInstallRecord(ctx, &rec)
	})
	if err != nil {
		return nil, err
	}
	s.writeAudit(ctx, actor, "package.rollback", audit.ResourceKindPackage, pkg.ID, audit.EffectAllow, nil, map[string]any{
		"fromVersion": rec.FromVersion,
		"toVersion":   rec.ToVersion,
		"revisionId":  rev.ID,
	}, "")
	return &rec, nil
}

// ListInstallRecords returns the package's install journal newest first.
func (s *Service) ListInstallRecords(ctx context.Context, namespace string) ([]domain.InstallRecord, error) {
	pkg, err := s.mustGetPackage(ctx, namespace)
	if err != nil {
		return nil, err
	}
	return s.repo.ListInstallRecords(ctx, pkg.ID)
}

// mustGetPackage loads a package by namespace or returns ErrNotFound.
func (s *Service) mustGetPackage(ctx context.Context, namespace string) (*domain.Package, error) {
	pkg, err := s.repo.GetPackageByNamespace(ctx, namespace)
	if err != nil {
		return nil, err
	}
	if pkg == nil {
		return nil, ErrNotFound
	}
	return pkg, nil
}

// checkDependencies verifies every dependency is installed, active and within
// the declared version range.
func (s *Service) checkDependencies(ctx context.Context, deps []domain.ManifestDependency) error {
	for _, d := range deps {
		rng, err := semver.ParseRange(d.Range) // already validated; cannot fail
		if err != nil {
			return fmt.Errorf("%w: dependency %q: %v", ErrInvalidInput, d.Namespace, err)
		}
		dep, err := s.repo.GetPackageByNamespace(ctx, d.Namespace)
		if err != nil {
			return err
		}
		if dep == nil {
			return fmt.Errorf("%w: dependency %q is not installed", ErrDependencyNotSatisfied, d.Namespace)
		}
		if dep.DisabledAt != nil {
			return fmt.Errorf("%w: dependency %q is disabled", ErrDependencyNotSatisfied, d.Namespace)
		}
		pub, err := s.repo.GetPublishedRevision(ctx, dep.ID)
		if err != nil {
			return err
		}
		if pub == nil {
			return fmt.Errorf("%w: dependency %q has no published revision", ErrDependencyNotSatisfied, d.Namespace)
		}
		v, err := semver.Parse(pub.Version)
		if err != nil {
			return fmt.Errorf("%w: dependency %q has unparseable version %q", ErrDependencyNotSatisfied, d.Namespace, pub.Version)
		}
		if !rng.Match(v) {
			return fmt.Errorf("%w: dependency %q version %s does not satisfy %q",
				ErrDependencyNotSatisfied, d.Namespace, pub.Version, d.Range)
		}
	}
	return nil
}

// checkExpandOnly enforces the upgrade rules against the currently published
// revision: no removed resources or fields, no field type changes and no
// required tightening. Nothing else may break existing data.
func (s *Service) checkExpandOnly(ctx context.Context, packageID string, m *domain.Manifest) error {
	pub, err := s.repo.GetPublishedRevision(ctx, packageID)
	if err != nil {
		return err
	}
	if pub == nil {
		return nil // registered but never published: nothing to protect
	}
	rev, err := s.repo.GetRevision(ctx, pub.RevisionID)
	if err != nil {
		return err
	}
	if rev == nil {
		return nil
	}

	resourceNames := map[string]string{} // resource row id -> logicalId
	for _, r := range mapSlice(rev.Snapshot["resources"]) {
		idStr, _ := r["id"].(string)
		logical, _ := r["logicalId"].(string)
		resourceNames[idStr] = logical
	}
	manifestResources := make(map[string]domain.ManifestResource, len(m.Resources))
	for _, r := range m.Resources {
		manifestResources[r.LogicalID] = r
	}
	for _, logical := range resourceNames {
		if _, ok := manifestResources[logical]; !ok {
			return fmt.Errorf("%w: upgrade cannot remove resource %q", ErrInstallConflict, logical)
		}
	}
	for _, f := range mapSlice(rev.Snapshot["fields"]) {
		resLogical := resourceNames[stringField(f, "resourceId")]
		fieldLogical := stringField(f, "logicalId")
		res, ok := manifestResources[resLogical]
		if !ok {
			continue // resource removal already reported
		}
		var mf *domain.ManifestField
		for i := range res.Fields {
			if res.Fields[i].LogicalID == fieldLogical {
				mf = &res.Fields[i]
				break
			}
		}
		if mf == nil {
			return fmt.Errorf("%w: upgrade cannot remove field %q of resource %q", ErrInstallConflict, fieldLogical, resLogical)
		}
		if typ := stringField(f, "fieldType"); typ != string(mf.Type) {
			return fmt.Errorf("%w: upgrade cannot change type of field %q from %q to %q",
				ErrInstallConflict, fieldLogical, typ, mf.Type)
		}
		if required, _ := f["required"].(bool); !required && mf.Required {
			return fmt.Errorf("%w: upgrade cannot make field %q of resource %q required",
				ErrInstallConflict, fieldLogical, resLogical)
		}
	}
	return nil
}

// applyManifest upserts the package definition, publishes a new revision and
// journals the operation, all in one transaction.
func (s *Service) applyManifest(ctx context.Context, m *domain.Manifest, existing *domain.Package, digest string, op domain.InstallOperation, fromVersion, actor string) (*domain.InstallRecord, error) {
	now := s.now()
	pkg := *existing
	pkg.Name = m.Name
	pkg.Kind = m.PackageKind
	pkg.Description = m.Description
	pkg.Version = m.Version
	pkg.UpdatedAt = now

	rec := domain.InstallRecord{
		ID:          id.New(),
		PackageID:   pkg.ID,
		Operation:   op,
		FromVersion: fromVersion,
		ToVersion:   m.Version,
		Outcome:     domain.InstallOutcomeSuccess,
		CreatedAt:   now,
	}

	err := dbtx.RunInTxOn(ctx, s.repo, func(ctx context.Context) error {
		if err := s.repo.UpdatePackage(ctx, &pkg); err != nil {
			return err
		}

		resourceIDs, err := s.syncResources(ctx, pkg.ID, m.Resources, now)
		if err != nil {
			return err
		}
		if err := s.syncFields(ctx, pkg, m.Resources, resourceIDs, now); err != nil {
			return err
		}
		if err := s.syncRelations(ctx, pkg.ID, m.Relations, resourceIDs, now); err != nil {
			return err
		}

		loaded, err := s.repo.LoadPublishedPackage(ctx, pkg.ID)
		if err != nil {
			return err
		}
		if err := validateForPublish(loaded); err != nil {
			return err
		}
		rev := domain.Revision{
			ID:             id.New(),
			PackageID:      pkg.ID,
			Version:        m.Version,
			Snapshot:       buildSnapshot(loaded, m.Seeds),
			ManifestDigest: digest,
			CreatedAt:      now,
			CreatedBy:      actor,
		}
		if err := s.repo.CreateRevision(ctx, &rev); err != nil {
			return err
		}
		pr := domain.PublishRecord{
			ID:          id.New(),
			PackageID:   pkg.ID,
			RevisionID:  rev.ID,
			Version:     m.Version,
			PublishedAt: now,
			PublishedBy: actor,
		}
		if err := s.repo.CreatePublishRecord(ctx, &pr); err != nil {
			return err
		}
		if s.schemaApplier != nil {
			for _, res := range loaded.Resources {
				if err := s.schemaApplier.Apply(ctx, pkg, res, rev); err != nil {
					return fmt.Errorf("apply schema for resource %s: %w", res.LogicalID, err)
				}
			}
		}
		if err := s.syncSeeds(ctx, m.Seeds, resourceIDs, actor); err != nil {
			return err
		}
		rec.RevisionID = rev.ID
		return s.repo.CreateInstallRecord(ctx, &rec)
	})
	if err != nil {
		return nil, err
	}
	roles, grants, workflows := seedCounts(m.Seeds)
	s.writeAudit(ctx, actor, "package."+string(op), audit.ResourceKindPackage, pkg.ID, audit.EffectAllow,
		nil, map[string]any{
			"version":    m.Version,
			"revisionId": rec.RevisionID,
			"seedRoles":  roles, "seedGrants": grants, "seedWorkflows": workflows,
		}, "")
	return &rec, nil
}

// syncResources upserts manifest resources by logical ID and removes staging
// resources the manifest no longer declares. Returns logicalID → row ID.
func (s *Service) syncResources(ctx context.Context, packageID string, manifest []domain.ManifestResource, now time.Time) (map[string]string, error) {
	existing, err := s.repo.ListResourcesByPackage(ctx, packageID)
	if err != nil {
		return nil, err
	}
	byLogical := make(map[string]*domain.Resource, len(existing))
	for i := range existing {
		byLogical[existing[i].LogicalID] = &existing[i]
	}
	ids := make(map[string]string, len(manifest))
	for _, mr := range manifest {
		if cur, ok := byLogical[mr.LogicalID]; ok {
			cur.Name = mr.Name
			cur.Kind = mr.Kind
			cur.Description = mr.Description
			cur.Label = labelOr(mr.Label, mr.Name)
			cur.PluralLabel = labelOr(mr.PluralLabel, cur.Label)
			cur.UpdatedAt = now
			if err := s.repo.UpdateResource(ctx, cur); err != nil {
				return nil, err
			}
			ids[mr.LogicalID] = cur.ID
			delete(byLogical, mr.LogicalID)
			continue
		}
		res := domain.Resource{
			ID:          id.New(),
			PackageID:   packageID,
			LogicalID:   mr.LogicalID,
			Name:        mr.Name,
			Kind:        mr.Kind,
			Description: mr.Description,
			Label:       labelOr(mr.Label, mr.Name),
			PluralLabel: labelOr(mr.PluralLabel, labelOr(mr.Label, mr.Name)),
			CreatedAt:   now,
			UpdatedAt:   now,
		}
		if err := s.repo.CreateResource(ctx, &res); err != nil {
			return nil, err
		}
		ids[mr.LogicalID] = res.ID
	}
	for _, leftover := range byLogical {
		if err := s.repo.DeleteResource(ctx, leftover.ID); err != nil {
			return nil, err
		}
	}
	return ids, nil
}

// syncFields upserts manifest fields per resource and removes staging fields
// the manifest no longer declares. Reference targets resolve against the
// freshly synced resources of this package or an installed dependency.
func (s *Service) syncFields(ctx context.Context, pkg domain.Package, manifest []domain.ManifestResource, resourceIDs map[string]string, now time.Time) error {
	for _, mr := range manifest {
		resourceID := resourceIDs[mr.LogicalID]
		existing, err := s.repo.ListFieldsByResource(ctx, resourceID)
		if err != nil {
			return err
		}
		byLogical := make(map[string]*domain.Field, len(existing))
		for i := range existing {
			byLogical[existing[i].LogicalID] = &existing[i]
		}
		for i, mf := range mr.Fields {
			refID, err := s.resolveReference(ctx, pkg.ID, mf.Reference, resourceIDs)
			if err != nil {
				return fmt.Errorf("field %q: %w", mf.LogicalID, err)
			}
			sortOrder := mf.SortOrder
			if sortOrder == 0 {
				sortOrder = i + 1
			}
			if cur, ok := byLogical[mf.LogicalID]; ok {
				cur.Name = mf.Name
				cur.Label = labelOr(mf.Label, mf.Name)
				cur.FieldType = mf.Type
				cur.Required = mf.Required
				cur.Unique = mf.Unique
				cur.Indexed = mf.Indexed
				cur.DefaultValue = mf.DefaultValue
				cur.Formula = mf.Formula
				cur.ReferenceResourceID = refID
				cur.SortOrder = sortOrder
				cur.UpdatedAt = now
				if err := s.repo.UpdateField(ctx, cur); err != nil {
					return err
				}
				delete(byLogical, mf.LogicalID)
				continue
			}
			f := domain.Field{
				ID:                  id.New(),
				ResourceID:          resourceID,
				LogicalID:           mf.LogicalID,
				Name:                mf.Name,
				Label:               labelOr(mf.Label, mf.Name),
				FieldType:           mf.Type,
				Required:            mf.Required,
				Unique:              mf.Unique,
				Indexed:             mf.Indexed,
				DefaultValue:        mf.DefaultValue,
				Formula:             mf.Formula,
				ReferenceResourceID: refID,
				SortOrder:           sortOrder,
				CreatedAt:           now,
				UpdatedAt:           now,
			}
			if err := s.repo.CreateField(ctx, &f); err != nil {
				return err
			}
		}
		for _, leftover := range byLogical {
			if err := s.repo.DeleteField(ctx, leftover.ID); err != nil {
				return err
			}
		}
	}
	return nil
}

// syncRelations upserts manifest relations by name and removes staging
// relations the manifest no longer declares.
func (s *Service) syncRelations(ctx context.Context, packageID string, manifest []domain.ManifestRelation, resourceIDs map[string]string, now time.Time) error {
	existing, err := s.repo.ListRelationsByPackage(ctx, packageID)
	if err != nil {
		return err
	}
	byName := make(map[string]*domain.Relation, len(existing))
	for i := range existing {
		byName[existing[i].Name] = &existing[i]
	}
	for _, mr := range manifest {
		if cur, ok := byName[mr.Name]; ok {
			delete(byName, mr.Name)
			if cur.SourceResourceID == resourceIDs[mr.Source] &&
				cur.TargetResourceID == resourceIDs[mr.Target] &&
				cur.Kind == domain.RelationKind(mr.Kind) && cur.OwnerField == mr.OwnerField {
				continue
			}
			// Relation identity is its name; endpoint or kind changes replace it.
			if err := s.repo.DeleteRelation(ctx, cur.ID); err != nil {
				return err
			}
		}
		rel := domain.Relation{
			ID:               id.New(),
			PackageID:        packageID,
			Name:             mr.Name,
			SourceResourceID: resourceIDs[mr.Source],
			TargetResourceID: resourceIDs[mr.Target],
			Kind:             domain.RelationKind(mr.Kind),
			OwnerField:       mr.OwnerField,
			CreatedAt:        now,
			UpdatedAt:        now,
		}
		if err := s.repo.CreateRelation(ctx, &rel); err != nil {
			return err
		}
	}
	for _, leftover := range byName {
		if err := s.repo.DeleteRelation(ctx, leftover.ID); err != nil {
			return err
		}
	}
	return nil
}

// resolveReference maps a manifest reference target ("resource" within the
// package or "namespace/resource" across packages) to a resource row ID.
func (s *Service) resolveReference(ctx context.Context, packageID, ref string, resourceIDs map[string]string) (string, error) {
	if ref == "" {
		return "", nil
	}
	if ns, logical, ok := strings.Cut(ref, "/"); ok {
		dep, err := s.repo.GetPackageByNamespace(ctx, ns)
		if err != nil {
			return "", err
		}
		if dep == nil {
			return "", fmt.Errorf("%w: reference target package %q is not installed", ErrDependencyNotSatisfied, ns)
		}
		res, err := s.repo.GetResourceByLogicalID(ctx, dep.ID, logical)
		if err != nil {
			return "", err
		}
		if res == nil {
			return "", fmt.Errorf("%w: reference target %q not found", ErrValidation, ref)
		}
		return res.ID, nil
	}
	resourceID, ok := resourceIDs[ref]
	if !ok {
		return "", fmt.Errorf("%w: reference target %q is not a resource of this package", ErrValidation, ref)
	}
	return resourceID, nil
}

// setPackageDisabled flips the package's disabled flag and journals it.
func (s *Service) setPackageDisabled(ctx context.Context, pkg *domain.Package, disabled bool, actor string) (*domain.InstallRecord, error) {
	op := domain.InstallOpReactivate
	action := "package.reactivate"
	if disabled {
		op = domain.InstallOpDeactivate
		action = "package.deactivate"
	}
	rec := domain.InstallRecord{
		ID:          id.New(),
		PackageID:   pkg.ID,
		Operation:   op,
		FromVersion: pkg.Version,
		ToVersion:   pkg.Version,
		Outcome:     domain.InstallOutcomeSuccess,
		CreatedAt:   s.now(),
	}
	err := dbtx.RunInTxOn(ctx, s.repo, func(ctx context.Context) error {
		if disabled {
			now := s.now()
			pkg.DisabledAt = &now
		} else {
			pkg.DisabledAt = nil
		}
		pkg.UpdatedAt = s.now()
		if err := s.repo.UpdatePackage(ctx, pkg); err != nil {
			return err
		}
		return s.repo.CreateInstallRecord(ctx, &rec)
	})
	if err != nil {
		return nil, err
	}
	s.writeAudit(ctx, actor, action, audit.ResourceKindPackage, pkg.ID, audit.EffectAllow, nil, map[string]any{"version": pkg.Version}, "")
	return &rec, nil
}

// recordInstallFailure best-effort journals a failed install or upgrade; it
// runs outside the rolled back transaction and only when the package row
// exists to attach the record to.
func (s *Service) recordInstallFailure(ctx context.Context, pkg *domain.Package, op domain.InstallOperation, fromVersion, toVersion string, cause error) {
	if pkg == nil {
		return // nothing to attach the record to on a failed first install
	}
	rec := domain.InstallRecord{
		ID:          id.New(),
		PackageID:   pkg.ID,
		Operation:   op,
		FromVersion: fromVersion,
		ToVersion:   toVersion,
		Outcome:     domain.InstallOutcomeFailed,
		Message:     cause.Error(),
		CreatedAt:   s.now(),
	}
	_ = s.repo.CreateInstallRecord(context.WithoutCancel(ctx), &rec)
}

// manifestDigest returns the SHA-256 hex of the canonical manifest JSON. The
// manifest is re-marshalled from the parsed struct so formatting and key
// order in the submitted document do not affect the digest.
func manifestDigest(m *domain.Manifest) (string, error) {
	canonical, err := json.Marshal(m)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(canonical)
	return hex.EncodeToString(sum[:]), nil
}

// compareVersions parses and compares two semver versions.
func compareVersions(a, b string) (int, error) {
	va, err := semver.Parse(a)
	if err != nil {
		return 0, err
	}
	vb, err := semver.Parse(b)
	if err != nil {
		return 0, err
	}
	return semver.Compare(va, vb), nil
}

// labelOr returns the label when set, else the fallback.
func labelOr(label, fallback string) string {
	if strings.TrimSpace(label) == "" {
		return fallback
	}
	return label
}

// stringField reads a string key from a snapshot map. Snapshots built in
// memory carry typed values (e.g. domain.FieldType) while snapshots loaded
// from JSONB carry plain strings, so accept both.
func stringField(m map[string]any, key string) string {
	switch v := m[key].(type) {
	case string:
		return v
	case fmt.Stringer:
		return v.String()
	case nil:
		return ""
	default:
		return fmt.Sprintf("%v", v)
	}
}
