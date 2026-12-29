package registry

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	domainmeta "github.com/huzibaile/metaweave/internal/domain/metadata"
	domain "github.com/huzibaile/metaweave/internal/domain/registry"
)

func TestPublishPullListAndAudit(t *testing.T) {
	key := newTestKey(t, "release-2026")
	svc, store, _ := testServiceWithKeys(key)
	req := signedRequest(t, key, "acme", "billing", "1.2.3", []byte("opaque registry artifact v1"))

	artifact, created, err := svc.Publish(context.Background(), testActor, req)
	mustNotError(t, err)
	if !created {
		t.Fatal("first publish must report created=true")
	}
	if artifact.Namespace != "acme" || artifact.Name != "billing" || artifact.Version != "1.2.3" {
		t.Fatalf("unexpected identity: %#v", artifact)
	}
	if artifact.Kind != string(domainmeta.PackageKindApplication) {
		t.Fatalf("kind = %q", artifact.Kind)
	}
	if artifact.SHA256 != sha256Hex(req.Archive) || artifact.Size != int64(len(req.Archive)) {
		t.Fatalf("archive binding wrong: %#v", artifact)
	}
	var parsed domainmeta.Manifest
	if err := json.Unmarshal(req.Manifest, &parsed); err != nil {
		t.Fatal(err)
	}
	digest, err := domain.ManifestDigest(&parsed)
	mustNotError(t, err)
	if artifact.ManifestDigest != digest || artifact.SignatureKeyID != key.id {
		t.Fatalf("manifest metadata wrong: %#v", artifact)
	}
	if !bytes.Equal(artifact.Manifest, req.Manifest) || !bytes.Equal(artifact.Archive, req.Archive) {
		t.Fatal("publish result did not retain exact manifest/archive bytes")
	}
	if artifact.Status != domain.StatusActive || artifact.PublishedBy != testActor || !artifact.PublishedAt.Equal(fixedTime) {
		t.Fatalf("publication metadata wrong: %#v", artifact)
	}
	if artifact.YankedAt != nil || artifact.YankReason != "" {
		t.Fatalf("new artifact unexpectedly yanked: %#v", artifact)
	}

	pulledManifest, err := svc.GetManifest(context.Background(), testActor, "acme", "billing", "1.2.3")
	mustNotError(t, err)
	if !bytes.Equal(pulledManifest.Manifest, req.Manifest) {
		t.Fatal("pulled manifest must be byte-for-byte installable input")
	}
	if pulledManifest.Archive != nil {
		t.Fatal("GetManifest must not return archive bytes")
	}
	pulledArchive, err := svc.GetArchive(context.Background(), testActor, "acme", "billing", "1.2.3")
	mustNotError(t, err)
	if !bytes.Equal(pulledArchive.Archive, req.Archive) || !bytes.Equal(pulledArchive.Manifest, req.Manifest) {
		t.Fatal("GetArchive returned wrong bytes")
	}

	versions, err := svc.ListVersions(context.Background(), testActor, "acme", "billing", domain.ListFilter{})
	mustNotError(t, err)
	if versions.Total != 1 || len(versions.Versions) != 1 {
		t.Fatalf("unexpected versions: %#v", versions)
	}
	if versions.Versions[0].Manifest != nil || versions.Versions[0].Archive != nil {
		t.Fatal("version list leaked manifest/archive")
	}
	if versions.Versions[0].SHA256 != artifact.SHA256 {
		t.Fatal("version list lost artifact metadata")
	}
	packages, err := svc.ListPackages(context.Background(), testActor, domain.ListFilter{})
	mustNotError(t, err)
	if packages.Total != 1 || len(packages.Packages) != 1 {
		t.Fatalf("unexpected package list: %#v", packages)
	}
	summary := packages.Packages[0]
	if summary.Namespace != "acme" || summary.Name != "billing" || summary.LatestVersion != "1.2.3" ||
		summary.Versions != 1 || summary.YankedVersions != 0 || summary.LatestPublishedAt == nil ||
		!summary.LatestPublishedAt.Equal(fixedTime) {
		t.Fatalf("unexpected package summary: %#v", summary)
	}

	actions := store.auditActions()
	if len(actions) != 1 || actions[0] != "registry.publish" {
		t.Fatalf("audit actions = %#v", actions)
	}
	store.mu.Lock()
	entry := store.audits[0]
	store.mu.Unlock()
	if entry.Actor != testActor || entry.Namespace != "acme" || entry.Name != "billing" || entry.Version != "1.2.3" {
		t.Fatalf("audit coordinates wrong: %#v", entry)
	}
	if entry.Detail["sha256"] != artifact.SHA256 || entry.Detail["manifestDigest"] != artifact.ManifestDigest ||
		entry.Detail["signatureKeyId"] != key.id || entry.Detail["idempotent"] != false {
		t.Fatalf("audit detail wrong: %#v", entry.Detail)
	}
	if !entry.CreatedAt.Equal(fixedTime) {
		t.Fatalf("audit time = %v", entry.CreatedAt)
	}
}

func TestPublishIdempotencyAndImmutableConflict(t *testing.T) {
	key := newTestKey(t, "immutable-key")
	svc, store, _ := testServiceWithKeys(key)
	ctx := context.Background()
	req := signedRequest(t, key, "acme", "billing", "1.0.0", []byte("immutable archive A"))

	first, created, err := svc.Publish(ctx, testActor, req)
	mustNotError(t, err)
	if !created {
		t.Fatal("first publish not created")
	}

	replay, created, err := svc.Publish(ctx, testActor, req)
	mustNotError(t, err)
	if created {
		t.Fatal("identical replay must return created=false")
	}
	if replay.SHA256 != first.SHA256 || replay.ManifestDigest != first.ManifestDigest || !replay.PublishedAt.Equal(first.PublishedAt) {
		t.Fatalf("idempotent replay changed metadata: first=%#v replay=%#v", first, replay)
	}
	if replay.Archive != nil {
		t.Fatal("idempotent replay should return stored metadata without archive")
	}

	// 同版本、同（无 assets）清单但不同 archive：archive sha 不同 → 409 语义。
	tamperedArchive := req
	tamperedArchive.Archive = []byte("different archive bytes")
	_, created, err = svc.Publish(ctx, testActor, tamperedArchive)
	wantCode(t, err, domain.ErrConflict)
	if created {
		t.Fatal("conflict must not report created")
	}

	// 同版本、同 archive，但清单内容不同（摘要不同）→ 冲突。
	otherManifest := newArtifactManifest(t, "acme", "billing", "1.0.0")
	otherManifest.Description = "changed after publication"
	otherReq := PublishRequest{Manifest: signManifest(t, key, otherManifest), Archive: req.Archive}
	_, _, err = svc.Publish(ctx, testActor, otherReq)
	wantCode(t, err, domain.ErrConflict)

	got, err := svc.GetArchive(ctx, testActor, "acme", "billing", "1.0.0")
	mustNotError(t, err)
	if !bytes.Equal(got.Archive, req.Archive) || got.ManifestDigest != first.ManifestDigest {
		t.Fatal("conflicting publish mutated immutable artifact")
	}
	actions := store.auditActions()
	if len(actions) != 2 || actions[0] != "registry.publish" || actions[1] != "registry.publish" {
		t.Fatalf("successful + idempotent should be audited, conflicts should not: %#v", actions)
	}
	store.mu.Lock()
	defer store.mu.Unlock()
	if store.audits[0].Detail["idempotent"] != false || store.audits[1].Detail["idempotent"] != true {
		t.Fatalf("audit idempotency flags wrong: %#v / %#v", store.audits[0].Detail, store.audits[1].Detail)
	}
}

func TestYankAndUnyankLifecycle(t *testing.T) {
	key := newTestKey(t, "yank-key")
	svc, store, _ := testServiceWithKeys(key)
	ctx := context.Background()
	req := signedRequest(t, key, "acme", "billing", "2.0.0", []byte("release to yank"))
	_, created, err := svc.Publish(ctx, testActor, req)
	mustNotError(t, err)
	if !created {
		t.Fatal("setup publish not created")
	}

	yanked, err := svc.Yank(ctx, testOther, "acme", "billing", "2.0.0", "CVE-2026-0001")
	mustNotError(t, err)
	if yanked.Status != domain.StatusYanked || yanked.YankReason != "CVE-2026-0001" ||
		yanked.YankedAt == nil || !yanked.YankedAt.Equal(fixedTime) {
		t.Fatalf("yank metadata wrong: %#v", yanked)
	}
	if yanked.SHA256 != sha256Hex(req.Archive) || yanked.ManifestDigest == "" || yanked.PublishedBy != testActor {
		t.Fatalf("yank mutated immutable metadata: %#v", yanked)
	}
	again, err := svc.Yank(ctx, testActor, "acme", "billing", "1.0.0", "missing")
	wantCode(t, err, domain.ErrNotFound)
	if again != nil {
		t.Fatal("yank of unknown artifact returned data")
	}
	again, err = svc.Yank(ctx, testActor, "acme", "billing", "2.0.0", "different reason")
	mustNotError(t, err)
	if again.YankReason != "CVE-2026-0001" || again.PublishedBy != testActor {
		t.Fatalf("idempotent yank changed stored reason/actor: %#v", again)
	}

	_, err = svc.GetManifest(ctx, testActor, "acme", "billing", "2.0.0")
	wantCode(t, err, domain.ErrYanked)
	_, err = svc.GetArchive(ctx, testActor, "acme", "billing", "2.0.0")
	wantCode(t, err, domain.ErrYanked)
	_, _, err = svc.Publish(ctx, testActor, req)
	wantCode(t, err, domain.ErrConflict)
	alt := signedRequest(t, key, "acme", "billing", "2.0.0", []byte("replacement must be rejected"))
	_, _, err = svc.Publish(ctx, testActor, alt)
	wantCode(t, err, domain.ErrConflict)

	versions, err := svc.ListVersions(ctx, testActor, "acme", "billing", domain.ListFilter{})
	mustNotError(t, err)
	if versions.Total != 0 || len(versions.Versions) != 0 {
		t.Fatalf("default list must exclude yanked versions: %#v", versions)
	}
	versions, err = svc.ListVersions(ctx, testActor, "acme", "billing", domain.ListFilter{IncludeYanked: true})
	mustNotError(t, err)
	if versions.Total != 1 || versions.Versions[0].Status != domain.StatusYanked ||
		versions.Versions[0].YankReason != "CVE-2026-0001" || versions.Versions[0].Manifest != nil {
		t.Fatalf("includeYanked version list wrong: %#v", versions)
	}
	packages, err := svc.ListPackages(ctx, testActor, domain.ListFilter{})
	mustNotError(t, err)
	if packages.Total != 0 || len(packages.Packages) != 0 {
		t.Fatalf("default package list must exclude only-yanked package: %#v", packages)
	}
	packages, err = svc.ListPackages(ctx, testActor, domain.ListFilter{IncludeYanked: true})
	mustNotError(t, err)
	if packages.Total != 1 || packages.Packages[0].Versions != 1 || packages.Packages[0].YankedVersions != 1 ||
		packages.Packages[0].LatestVersion != "" || packages.Packages[0].LatestPublishedAt != nil {
		t.Fatalf("only-yanked package summary wrong: %#v", packages.Packages)
	}

	restored, err := svc.Unyank(ctx, testActor, "acme", "billing", "2.0.0")
	mustNotError(t, err)
	if restored.Status != domain.StatusActive || restored.YankedAt != nil || restored.YankReason != "" ||
		!restored.PublishedAt.Equal(fixedTime) || restored.SHA256 != sha256Hex(req.Archive) {
		t.Fatalf("unyank restored wrong metadata: %#v", restored)
	}
	restoredAgain, err := svc.Unyank(ctx, testActor, "acme", "billing", "2.0.0")
	mustNotError(t, err)
	if restoredAgain.Status != domain.StatusActive {
		t.Fatal("idempotent unyank changed status")
	}
	got, err := svc.GetArchive(ctx, testActor, "acme", "billing", "2.0.0")
	mustNotError(t, err)
	if !bytes.Equal(got.Archive, req.Archive) {
		t.Fatal("unyank did not restore original immutable archive")
	}
	replayed, created, err := svc.Publish(ctx, testActor, req)
	mustNotError(t, err)
	if created || replayed.Status != domain.StatusActive {
		t.Fatal("same content after unyank should be an idempotent replay")
	}
	_, _, err = svc.Publish(ctx, testActor, alt)
	wantCode(t, err, domain.ErrConflict)

	reYanked, err := svc.Yank(ctx, testActor, "acme", "billing", "2.0.0", "withdrawn again")
	mustNotError(t, err)
	if reYanked.YankReason != "withdrawn again" || reYanked.Status != domain.StatusYanked {
		t.Fatalf("new yank after unyank did not update reason: %#v", reYanked)
	}
	actions := strings.Join(store.auditActions(), ",")
	wantActions := "registry.publish,registry.yank,registry.yank,registry.unyank,registry.unyank,registry.publish,registry.yank"
	if actions != wantActions {
		t.Fatalf("audit actions = %q, want %q", actions, wantActions)
	}
}

func TestPublishRejectsSignatureFailures(t *testing.T) {
	keyA := newTestKey(t, "trusted-a")
	keyB := newTestKey(t, "trusted-b")
	unknown := newTestKey(t, "unknown-key")
	base := signedRequest(t, keyA, "acme", "billing", "1.0.0", []byte("signed archive"))

	t.Run("unsigned", func(t *testing.T) {
		svc, store, _ := testServiceWithKeys(keyA)
		manifest := newArtifactManifest(t, "acme", "billing", "1.0.0")
		raw, err := json.Marshal(manifest)
		mustNotError(t, err)
		_, _, err = svc.Publish(context.Background(), testActor, PublishRequest{Manifest: raw, Archive: base.Archive})
		wantCode(t, err, domain.ErrSignatureRequired)
		if len(store.artifacts) != 0 || len(store.audits) != 0 {
			t.Fatal("unsigned publish persisted data or audit")
		}
	})

	t.Run("tampered manifest", func(t *testing.T) {
		svc, store, _ := testServiceWithKeys(keyA)
		var manifest domainmeta.Manifest
		if err := json.Unmarshal(base.Manifest, &manifest); err != nil {
			t.Fatal(err)
		}
		manifest.Description = "tampered description"
		raw, err := json.Marshal(&manifest)
		mustNotError(t, err)
		_, _, err = svc.Publish(context.Background(), testActor, PublishRequest{Manifest: raw, Archive: base.Archive})
		wantCode(t, err, domain.ErrInvalidSignature)
		if len(store.artifacts) != 0 {
			t.Fatal("tampered manifest persisted")
		}
	})

	t.Run("tampered signature value", func(t *testing.T) {
		svc, _, _ := testServiceWithKeys(keyA)
		var manifest domainmeta.Manifest
		if err := json.Unmarshal(base.Manifest, &manifest); err != nil {
			t.Fatal(err)
		}
		signature, err := base64.StdEncoding.DecodeString(manifest.Signature.Value)
		mustNotError(t, err)
		signature[0] ^= 0xff
		manifest.Signature.Value = base64.StdEncoding.EncodeToString(signature)
		raw, err := json.Marshal(&manifest)
		mustNotError(t, err)
		_, _, err = svc.Publish(context.Background(), testActor, PublishRequest{Manifest: raw, Archive: base.Archive})
		wantCode(t, err, domain.ErrInvalidSignature)
	})

	t.Run("claim trusted id but signed by another key", func(t *testing.T) {
		svc, _, _ := testServiceWithKeys(keyA, keyB)
		manifest := newArtifactManifest(t, "acme", "billing", "1.0.0")
		// 用 B 的私钥签名，但把 keyId 伪造成受信的 A。
		raw := signManifest(t, testKey{id: keyA.id, pub: keyB.pub, priv: keyB.priv}, manifest)
		_, _, err := svc.Publish(context.Background(), testActor, PublishRequest{Manifest: raw, Archive: base.Archive})
		wantCode(t, err, domain.ErrInvalidSignature)
	})

	t.Run("unknown key", func(t *testing.T) {
		svc, store, _ := testServiceWithKeys(keyA)
		req := signedRequest(t, unknown, "acme", "billing", "1.0.0", base.Archive)
		_, _, err := svc.Publish(context.Background(), testActor, req)
		wantCode(t, err, domain.ErrUntrustedKey)
		if len(store.artifacts) != 0 {
			t.Fatal("unknown-key artifact persisted")
		}
	})

	t.Run("malformed signature algorithm is invalid input", func(t *testing.T) {
		svc, _, _ := testServiceWithKeys(keyA)
		var manifest domainmeta.Manifest
		if err := json.Unmarshal(base.Manifest, &manifest); err != nil {
			t.Fatal(err)
		}
		manifest.Signature.Algorithm = "rsa"
		raw, err := json.Marshal(&manifest)
		mustNotError(t, err)
		_, _, err = svc.Publish(context.Background(), testActor, PublishRequest{Manifest: raw, Archive: base.Archive})
		wantCode(t, err, domain.ErrInvalidInput)
	})
}

func TestKeyRegistrationRevocationAndRestart(t *testing.T) {
	keyA := newTestKey(t, "key-a")
	keyB := newTestKey(t, "key-b")
	keyC := newTestKey(t, "key-c")
	svc, store, trusted := testServiceWithKeys(keyA)
	ctx := context.Background()

	reqB := signedRequest(t, keyB, "acme", "billing", "1.0.0", []byte("signed by B"))
	_, _, err := svc.Publish(ctx, testActor, reqB)
	wantCode(t, err, domain.ErrUntrustedKey)

	registered, err := svc.RegisterKey(ctx, testActor, keyB.id, base64.StdEncoding.EncodeToString(keyB.pub))
	mustNotError(t, err)
	if registered.Status != domain.KeyActive || registered.PublicKeyBase64 != base64.StdEncoding.EncodeToString(keyB.pub) ||
		!registered.CreatedAt.Equal(fixedTime) || registered.RevokedAt != nil {
		t.Fatalf("registered key wrong: %#v", registered)
	}
	duplicate, err := svc.RegisterKey(ctx, testActor, keyB.id, base64.StdEncoding.EncodeToString(keyB.pub))
	mustNotError(t, err)
	if duplicate.KeyID != keyB.id || !duplicate.CreatedAt.Equal(registered.CreatedAt) {
		t.Fatalf("duplicate registration changed key: %#v", duplicate)
	}
	_, err = svc.RegisterKey(ctx, testActor, keyB.id, base64.StdEncoding.EncodeToString(keyC.pub))
	wantCode(t, err, domain.ErrKeyConflict)
	_, err = svc.RegisterKey(ctx, testActor, keyA.id, base64.StdEncoding.EncodeToString(keyC.pub))
	wantCode(t, err, domain.ErrKeyConflict)
	_, err = svc.RegisterKey(ctx, testActor, keyA.id, base64.StdEncoding.EncodeToString(keyA.pub))
	mustNotError(t, err)
	_, err = svc.RegisterKey(ctx, testActor, "bad key id", base64.StdEncoding.EncodeToString(keyC.pub))
	wantCode(t, err, domain.ErrInvalidInput)
	_, err = svc.RegisterKey(ctx, testActor, keyC.id, "not-base64")
	wantCode(t, err, domain.ErrInvalidInput)

	artifactB, created, err := svc.Publish(ctx, testOther, reqB)
	mustNotError(t, err)
	if !created || artifactB.SignatureKeyID != keyB.id {
		t.Fatalf("registered active key could not publish: %#v", artifactB)
	}
	keys, err := svc.ListKeys(ctx, testActor)
	mustNotError(t, err)
	if len(keys) != 2 || keys[0].KeyID != keyA.id || keys[1].KeyID != keyB.id {
		t.Fatalf("key list = %#v", keys)
	}

	revoked, err := svc.RevokeKey(ctx, testActor, keyB.id)
	mustNotError(t, err)
	if revoked.Status != domain.KeyRevoked || revoked.RevokedAt == nil || !revoked.RevokedAt.Equal(fixedTime) {
		t.Fatalf("revoked key wrong: %#v", revoked)
	}
	again, err := svc.RevokeKey(ctx, testActor, keyB.id)
	mustNotError(t, err)
	if again.Status != domain.KeyRevoked || !again.RevokedAt.Equal(fixedTime) {
		t.Fatal("idempotent revoke changed key")
	}
	_, err = svc.RevokeKey(ctx, testActor, "does-not-exist")
	wantCode(t, err, domain.ErrNotFound)
	_, err = svc.RegisterKey(ctx, testActor, keyB.id, base64.StdEncoding.EncodeToString(keyB.pub))
	wantCode(t, err, domain.ErrKeyConflict)

	_, err = svc.GetManifest(ctx, testActor, "acme", "billing", "1.0.0")
	wantCode(t, err, domain.ErrKeyRevoked)
	_, err = svc.GetArchive(ctx, testActor, "acme", "billing", "1.0.0")
	wantCode(t, err, domain.ErrKeyRevoked)
	_, _, err = svc.Publish(ctx, testActor, signedRequest(t, keyB, "acme", "billing", "1.0.1", []byte("new B release")))
	wantCode(t, err, domain.ErrKeyRevoked)

	// 重建服务（模拟重启）仍从仓储读出 revoked 行，吊销不能因重启失效。
	restarted := NewService(store, WithTrustedKeys(trusted), WithClock(func() time.Time { return fixedTime }))
	_, err = restarted.GetManifest(ctx, testActor, "acme", "billing", "1.0.0")
	wantCode(t, err, domain.ErrKeyRevoked)
	_, _, err = restarted.Publish(ctx, testActor, signedRequest(t, keyB, "acme", "billing", "1.0.2", []byte("post restart")))
	wantCode(t, err, domain.ErrKeyRevoked)

	// Bootstrap-only key 的吊销必须物化成持久 revoked 行。
	bootstrapRevoked, err := restarted.RevokeKey(ctx, testActor, keyA.id)
	mustNotError(t, err)
	if bootstrapRevoked.Status != domain.KeyRevoked || bootstrapRevoked.RevokedAt == nil {
		t.Fatalf("bootstrap key revoke not materialized: %#v", bootstrapRevoked)
	}
	storedA, err := store.GetKey(ctx, keyA.id)
	mustNotError(t, err)
	if storedA.Status != domain.KeyRevoked || storedA.RevokedAt == nil {
		t.Fatalf("bootstrap key DB row not persisted revoked: %#v", storedA)
	}
	_, _, err = restarted.Publish(ctx, testActor, signedRequest(t, keyA, "acme", "billing", "2.0.0", []byte("post bootstrap revoke")))
	wantCode(t, err, domain.ErrKeyRevoked)

	actions := strings.Join(store.auditActions(), ",")
	if !strings.Contains(actions, "registry.key.register") || !strings.Contains(actions, "registry.key.revoke") {
		t.Fatalf("key audit actions missing: %s", actions)
	}
}

func TestPublishSizeLimitsAndClamping(t *testing.T) {
	key := newTestKey(t, "limits-key")
	ctx := context.Background()
	svc, store, _ := testServiceWithKeys(key)
	req := signedRequest(t, key, "acme", "billing", "1.0.0", []byte("12345"))
	manifestLen, archiveLen := int64(len(req.Manifest)), int64(len(req.Archive))

	exactStore := newMemStore()
	exact, _, err := NewService(exactStore, WithTrustedKeys(map[string]ed25519.PublicKey{key.id: key.pub}),
		WithLimits(manifestLen, archiveLen)).Publish(ctx, testActor, req)
	mustNotError(t, err)
	if exact == nil {
		t.Fatal("exact limit publish returned nil artifact")
	}

	manifestStore := newMemStore()
	tooSmallManifest := NewService(manifestStore, WithTrustedKeys(map[string]ed25519.PublicKey{key.id: key.pub}),
		WithLimits(manifestLen-1, archiveLen))
	_, _, err = tooSmallManifest.Publish(ctx, testActor, req)
	wantCode(t, err, domain.ErrTooLarge)
	if len(manifestStore.artifacts) != 0 || len(manifestStore.audits) != 0 {
		t.Fatal("oversized manifest persisted or audited")
	}

	archiveStore := newMemStore()
	tooSmallArchive := NewService(archiveStore, WithTrustedKeys(map[string]ed25519.PublicKey{key.id: key.pub}),
		WithLimits(manifestLen, archiveLen-1))
	_, _, err = tooSmallArchive.Publish(ctx, testActor, req)
	wantCode(t, err, domain.ErrTooLarge)
	if len(archiveStore.artifacts) != 0 {
		t.Fatal("oversized archive persisted")
	}

	_, _, err = svc.Publish(ctx, testActor, PublishRequest{Manifest: req.Manifest})
	wantCode(t, err, domain.ErrInvalidInput)
	_, _, err = svc.Publish(ctx, testActor, PublishRequest{Archive: req.Archive})
	wantCode(t, err, domain.ErrInvalidInput)
	_, _, err = svc.Publish(ctx, testActor, PublishRequest{Manifest: []byte("{"), Archive: req.Archive})
	wantCode(t, err, domain.ErrInvalidInput)
	_, _, err = svc.Publish(ctx, "   ", req)
	wantCode(t, err, domain.ErrUnauthenticated)
	if len(store.artifacts) != 0 || len(store.audits) != 0 {
		t.Fatal("failed publish persisted data")
	}

	if got := svc.Limits(); got.ManifestBytes != domain.DefaultMaxManifestBytes || got.ArchiveBytes != domain.DefaultMaxArchiveBytes {
		t.Fatalf("default limits wrong: %#v", got)
	}
	clamped := NewService(newMemStore(), WithLimits(-1, 1<<40)).Limits()
	if clamped.ManifestBytes != domain.DefaultMaxManifestBytes || clamped.ArchiveBytes != domain.HardMaxArchiveBytes {
		t.Fatalf("clamped limits wrong: %#v", clamped)
	}
	upper := NewService(newMemStore(), WithLimits(1<<40, 1<<40)).Limits()
	if upper.ManifestBytes != domain.HardMaxManifestBytes || upper.ArchiveBytes != domain.HardMaxArchiveBytes {
		t.Fatalf("hard upper limits wrong: %#v", upper)
	}

	// 即使配置被钳制到硬上限，也不能接受超过硬上限的字节。
	hardSvc := NewService(newMemStore(), WithTrustedKeys(map[string]ed25519.PublicKey{key.id: key.pub}),
		WithLimits(1<<40, 1<<40))
	hugeManifest := bytes.Repeat([]byte(" "), int(domain.HardMaxManifestBytes)+1)
	_, _, err = hardSvc.Publish(ctx, testActor, PublishRequest{Manifest: hugeManifest, Archive: req.Archive})
	wantCode(t, err, domain.ErrTooLarge)
	hugeArchive := make([]byte, int(domain.HardMaxArchiveBytes)+1)
	_, _, err = hardSvc.Publish(ctx, testActor, PublishRequest{Manifest: req.Manifest, Archive: hugeArchive})
	wantCode(t, err, domain.ErrTooLarge)
}

func TestAuthorizerDeniesOperations(t *testing.T) {
	key := newTestKey(t, "authz-key")
	store := newMemStore()
	ctx := context.Background()
	req := signedRequest(t, key, "acme", "billing", "1.0.0", []byte("authz archive"))

	allowed := NewService(store, WithTrustedKeys(map[string]ed25519.PublicKey{key.id: key.pub}), WithClock(func() time.Time { return fixedTime }))
	_, _, err := allowed.Publish(ctx, testActor, req)
	mustNotError(t, err)

	deny := &denyAuthorizer{}
	restricted := NewService(store, WithTrustedKeys(map[string]ed25519.PublicKey{key.id: key.pub}),
		WithAuthorizer(deny), WithClock(func() time.Time { return fixedTime }))

	tests := []struct {
		action string
		call   func() error
	}{
		{domain.ActionRead, func() error {
			_, err := restricted.GetManifest(ctx, testActor, "acme", "billing", "1.0.0")
			return err
		}},
		{domain.ActionRead, func() error {
			_, err := restricted.GetArchive(ctx, testActor, "acme", "billing", "1.0.0")
			return err
		}},
		{domain.ActionRead, func() error {
			_, err := restricted.ListVersions(ctx, testActor, "acme", "billing", domain.ListFilter{})
			return err
		}},
		{domain.ActionRead, func() error {
			_, err := restricted.ListPackages(ctx, testActor, domain.ListFilter{NamespacePrefix: "acme"})
			return err
		}},
		{domain.ActionPublish, func() error {
			_, _, err := restricted.Publish(ctx, testActor, signedRequest(t, key, "acme", "billing", "1.0.1", []byte("new release")))
			return err
		}},
		{domain.ActionYank, func() error {
			_, err := restricted.Yank(ctx, testActor, "acme", "billing", "1.0.0", "blocked")
			return err
		}},
		{domain.ActionKey, func() error {
			_, err := restricted.RegisterKey(ctx, testActor, "new-key", base64.StdEncoding.EncodeToString(newTestKey(t, "new-key").pub))
			return err
		}},
		{domain.ActionKey, func() error {
			_, err := restricted.RevokeKey(ctx, testActor, key.id)
			return err
		}},
		{domain.ActionKey, func() error {
			_, err := restricted.ListKeys(ctx, testActor)
			return err
		}},
	}
	for _, test := range tests {
		deny.deniedAction = test.action
		wantCode(t, test.call(), domain.ErrForbidden)
	}
	// 被拒绝的写操作没有改动状态。
	got, err := allowed.GetManifest(ctx, testActor, "acme", "billing", "1.0.0")
	mustNotError(t, err)
	if got.Status != domain.StatusActive {
		t.Fatal("denied publish/yank changed existing artifact")
	}
	_, err = allowed.GetManifest(ctx, testActor, "acme", "billing", "1.0.1")
	wantCode(t, err, domain.ErrNotFound)

	// 任意 Authorizer 错误都按拒绝处理，不泄露为 2xx；空 actor 在权限查询前拒绝。
	rawErr := &denyAuthorizer{deniedAction: domain.ActionRead, err: errors.New("policy backend unavailable")}
	failing := NewService(store, WithTrustedKeys(map[string]ed25519.PublicKey{key.id: key.pub}), WithAuthorizer(rawErr))
	_, err = failing.GetManifest(ctx, testActor, "acme", "billing", "1.0.0")
	wantCode(t, err, domain.ErrForbidden)
	_, err = failing.GetManifest(ctx, "", "acme", "billing", "1.0.0")
	wantCode(t, err, domain.ErrUnauthenticated)
	if len(rawErr.seen) != 1 {
		t.Fatalf("authorizer should not be called without actor: %#v", rawErr.seen)
	}
}

func TestStoredArtifactTamperingDetected(t *testing.T) {
	key := newTestKey(t, "integrity-key")
	ctx := context.Background()

	t.Run("manifest row bytes", func(t *testing.T) {
		svc, store, _ := testServiceWithKeys(key)
		req := signedRequest(t, key, "acme", "billing", "1.0.0", []byte("integrity archive"))
		_, _, err := svc.Publish(ctx, testActor, req)
		mustNotError(t, err)
		stored := store.artifacts[artifactKey("acme", "billing", "1.0.0")]
		stored.Manifest = bytes.Replace(stored.Manifest, []byte("registry test artifact"), []byte("tampered row manifest"), 1)
		_, err = svc.GetManifest(ctx, testActor, "acme", "billing", "1.0.0")
		wantCode(t, err, domain.ErrIntegrity)
	})

	t.Run("archive bytes", func(t *testing.T) {
		svc, store, _ := testServiceWithKeys(key)
		req := signedRequest(t, key, "acme", "billing", "1.0.0", []byte("integrity archive"))
		_, _, err := svc.Publish(ctx, testActor, req)
		mustNotError(t, err)
		stored := store.artifacts[artifactKey("acme", "billing", "1.0.0")]
		stored.Archive = append([]byte(nil), stored.Archive...)
		stored.Archive[0] ^= 0xff
		_, err = svc.GetArchive(ctx, testActor, "acme", "billing", "1.0.0")
		wantCode(t, err, domain.ErrIntegrity)
	})

	t.Run("metadata sha256", func(t *testing.T) {
		svc, store, _ := testServiceWithKeys(key)
		req := signedRequest(t, key, "acme", "billing", "1.0.0", []byte("integrity archive"))
		_, _, err := svc.Publish(ctx, testActor, req)
		mustNotError(t, err)
		stored := store.artifacts[artifactKey("acme", "billing", "1.0.0")]
		stored.SHA256 = strings.Repeat("0", 64)
		_, err = svc.GetArchive(ctx, testActor, "acme", "billing", "1.0.0")
		wantCode(t, err, domain.ErrIntegrity)
	})

	t.Run("database key conflicts with bootstrap", func(t *testing.T) {
		svc, store, _ := testServiceWithKeys(key)
		other := newTestKey(t, "other")
		now := fixedTime
		if err := store.CreateKey(ctx, &domain.Key{
			KeyID: key.id, PublicKeyBase64: base64.StdEncoding.EncodeToString(other.pub),
			Status: domain.KeyActive, CreatedAt: now,
		}); err != nil {
			t.Fatal(err)
		}
		_, _, err := svc.Publish(ctx, testActor, signedRequest(t, key, "acme", "billing", "1.0.0", []byte("integrity archive")))
		wantCode(t, err, domain.ErrIntegrity)
	})
}

func TestListFiltersSortAndPagination(t *testing.T) {
	key := newTestKey(t, "list-key")
	svc, _, _ := testServiceWithKeys(key)
	ctx := context.Background()
	publish := func(namespace, name, version string, archive string) {
		t.Helper()
		_, _, err := svc.Publish(ctx, testActor, signedRequest(t, key, namespace, name, version, []byte(archive)))
		mustNotError(t, err)
	}
	publish("acme", "billing", "1.0.0", "billing-100")
	publish("acme", "billing", "1.10.0", "billing-1100")
	publish("acme", "billing", "1.2.0", "billing-120")
	publish("acme", "crm", "1.0.0", "crm-100")
	publish("other", "billing", "1.0.0", "other-billing-100")
	publish("acme", "billing", "2.0.0", "billing-200")
	_, err := svc.Yank(ctx, testActor, "acme", "billing", "2.0.0", "withdraw 2.0.0")
	mustNotError(t, err)

	// SemVer 而不是字典序：1.10.0 > 1.2.0 > 1.0.0；yanked 2.0.0 默认排除。
	versions, err := svc.ListVersions(ctx, testActor, "acme", "billing", domain.ListFilter{})
	mustNotError(t, err)
	gotVersions := make([]string, len(versions.Versions))
	for i, version := range versions.Versions {
		gotVersions[i] = version.Version
	}
	if strings.Join(gotVersions, ",") != "1.10.0,1.2.0,1.0.0" || versions.Total != 3 {
		t.Fatalf("versions order/filter wrong: %v total=%d", gotVersions, versions.Total)
	}

	versions, err = svc.ListVersions(ctx, testActor, "acme", "billing", domain.ListFilter{IncludeYanked: true})
	mustNotError(t, err)
	gotVersions = gotVersions[:0]
	for _, version := range versions.Versions {
		gotVersions = append(gotVersions, version.Version)
		if version.Manifest != nil || version.Archive != nil {
			t.Fatal("includeYanked version list leaked payload")
		}
	}
	if strings.Join(gotVersions, ",") != "2.0.0,1.10.0,1.2.0,1.0.0" || versions.Total != 4 {
		t.Fatalf("includeYanked versions wrong: %v total=%d", gotVersions, versions.Total)
	}

	page, err := svc.ListVersions(ctx, testActor, "acme", "billing", domain.ListFilter{Limit: 2, Offset: 1})
	mustNotError(t, err)
	if page.Total != 3 || page.Limit != 2 || page.Offset != 1 || len(page.Versions) != 2 ||
		page.Versions[0].Version != "1.2.0" || page.Versions[1].Version != "1.0.0" {
		t.Fatalf("version pagination wrong: %#v", page)
	}
	beyond, err := svc.ListVersions(ctx, testActor, "acme", "billing", domain.ListFilter{Limit: 999, Offset: 99})
	mustNotError(t, err)
	if beyond.Total != 3 || beyond.Limit != domain.MaxListLimit || beyond.Offset != 99 ||
		beyond.Versions == nil || len(beyond.Versions) != 0 {
		t.Fatalf("limit clamp/offset beyond wrong: %#v", beyond)
	}
	negative, err := svc.ListVersions(ctx, testActor, "acme", "billing", domain.ListFilter{Limit: -1, Offset: -5})
	mustNotError(t, err)
	if negative.Limit != domain.DefaultVersionListLimit || negative.Offset != 0 {
		t.Fatalf("negative paging not normalized: %#v", negative)
	}

	packages, err := svc.ListPackages(ctx, testActor, domain.ListFilter{})
	mustNotError(t, err)
	if packages.Total != 3 || len(packages.Packages) != 3 ||
		packages.Packages[0].Name != "billing" || packages.Packages[0].Namespace != "acme" ||
		packages.Packages[0].LatestVersion != "1.10.0" || packages.Packages[0].Versions != 3 ||
		packages.Packages[1].Name != "crm" || packages.Packages[1].Versions != 1 {
		t.Fatalf("package aggregation/order wrong: %#v", packages)
	}
	prefixed, err := svc.ListPackages(ctx, testActor, domain.ListFilter{NamespacePrefix: "acme", NamePrefix: "bill"})
	mustNotError(t, err)
	if prefixed.Total != 1 || len(prefixed.Packages) != 1 || prefixed.Packages[0].Name != "billing" {
		t.Fatalf("prefix filter wrong: %#v", prefixed)
	}
	withYanked, err := svc.ListPackages(ctx, testActor, domain.ListFilter{NamespacePrefix: "acme", IncludeYanked: true})
	mustNotError(t, err)
	billing := withYanked.Packages[0]
	if withYanked.Total != 2 || billing.Versions != 4 || billing.YankedVersions != 1 ||
		billing.LatestVersion != "1.10.0" || billing.LatestPublishedAt == nil {
		t.Fatalf("yanked aggregation wrong: %#v", billing)
	}
	packagePage, err := svc.ListPackages(ctx, testActor, domain.ListFilter{Limit: 1, Offset: 1})
	mustNotError(t, err)
	if packagePage.Total != 3 || packagePage.Limit != 1 || packagePage.Offset != 1 || len(packagePage.Packages) != 1 ||
		packagePage.Packages[0].Name != "crm" {
		t.Fatalf("package pagination wrong: %#v", packagePage)
	}
	_, err = svc.ListPackages(ctx, testActor, domain.ListFilter{NamespacePrefix: "_bad"})
	wantCode(t, err, domain.ErrInvalidInput)
	_, err = svc.ListPackages(ctx, testActor, domain.ListFilter{NamePrefix: "Bad"})
	wantCode(t, err, domain.ErrInvalidInput)
	_, err = svc.ListPackages(ctx, testActor, domain.ListFilter{NamePrefix: "a..b"})
	wantCode(t, err, domain.ErrInvalidInput)
}
