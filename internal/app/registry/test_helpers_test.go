package registry

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"sync"
	"testing"
	"time"

	domainmeta "github.com/huzibaile/metaweave/internal/domain/metadata"
	domain "github.com/huzibaile/metaweave/internal/domain/registry"
)

const (
	testActor = "11111111-1111-4111-8111-111111111111"
	testOther = "22222222-2222-4222-8222-222222222222"
)

var fixedTime = time.Date(2026, 12, 20, 7, 0, 0, 0, time.UTC)

type testKey struct {
	id   string
	pub  ed25519.PublicKey
	priv ed25519.PrivateKey
}

func newTestKey(t *testing.T, id string) testKey {
	t.Helper()
	seed := sha256.Sum256([]byte("metaweave-registry-test-key:" + id))
	priv := ed25519.NewKeyFromSeed(seed[:])
	pub := priv.Public().(ed25519.PublicKey)
	return testKey{id: id, pub: pub, priv: priv}
}

func newArtifactManifest(t *testing.T, namespace, name, version string) *domainmeta.Manifest {
	t.Helper()
	return &domainmeta.Manifest{
		APIVersion:  domainmeta.ManifestAPIVersion,
		Kind:        domainmeta.ManifestKind,
		Namespace:   namespace,
		Name:        name,
		PackageKind: domainmeta.PackageKindApplication,
		Version:     version,
		Description: "registry test artifact",
	}
}

func signManifest(t *testing.T, key testKey, manifest *domainmeta.Manifest) []byte {
	t.Helper()
	if err := manifest.Sign(key.id, key.priv); err != nil {
		t.Fatalf("sign manifest: %v", err)
	}
	raw, err := json.Marshal(manifest)
	if err != nil {
		t.Fatalf("marshal manifest: %v", err)
	}
	return raw
}

func signedRequest(t *testing.T, key testKey, namespace, name, version string, archive []byte) PublishRequest {
	t.Helper()
	return PublishRequest{
		Manifest: signManifest(t, key, newArtifactManifest(t, namespace, name, version)),
		Archive:  append([]byte(nil), archive...),
	}
}

// memStore 是 app/registry.Store 的完整内存实现，复制边界模拟 SQL 仓储的
// 值语义。它也只通过 RunInTx 的接口暴露原子性（无嵌套事务的简化实现）。
type memStore struct {
	mu        sync.Mutex
	artifacts map[string]*domain.Artifact
	keys      map[string]*domain.Key
	audits    []domain.AuditEntry

	// 可选故障注入，用来验证审计失败回滚/破坏数据完整性检测。
	appendAuditErr error
	updateCalls    int
}

func newMemStore() *memStore {
	return &memStore{
		artifacts: make(map[string]*domain.Artifact),
		keys:      make(map[string]*domain.Key),
	}
}

func artifactKey(namespace, name, version string) string {
	return namespace + "\x00" + name + "\x00" + version
}

func copyTime(t *time.Time) *time.Time {
	if t == nil {
		return nil
	}
	v := *t
	return &v
}

func cloneArtifact(value *domain.Artifact) *domain.Artifact {
	if value == nil {
		return nil
	}
	clone := *value
	clone.Manifest = append([]byte(nil), value.Manifest...)
	clone.Archive = append([]byte(nil), value.Archive...)
	clone.YankedAt = copyTime(value.YankedAt)
	return &clone
}

func cloneKey(value *domain.Key) *domain.Key {
	if value == nil {
		return nil
	}
	clone := *value
	clone.RevokedAt = copyTime(value.RevokedAt)
	return &clone
}

func (m *memStore) GetArtifact(_ context.Context, namespace, name, version string) (*domain.Artifact, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	value := m.artifacts[artifactKey(namespace, name, version)]
	if value == nil {
		return nil, domain.ErrNotFound
	}
	clone := cloneArtifact(value)
	// 与 PostgreSQL GetArtifact 一样不选择 archive 列。
	clone.Archive = nil
	return clone, nil
}

func (m *memStore) GetArchive(_ context.Context, namespace, name, version string) ([]byte, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	value := m.artifacts[artifactKey(namespace, name, version)]
	if value == nil {
		return nil, domain.ErrNotFound
	}
	return append([]byte(nil), value.Archive...), nil
}

func (m *memStore) CreateArtifact(_ context.Context, artifact *domain.Artifact) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	key := artifactKey(artifact.Namespace, artifact.Name, artifact.Version)
	if _, exists := m.artifacts[key]; exists {
		return domain.ErrConflict
	}
	m.artifacts[key] = cloneArtifact(artifact)
	return nil
}

func (m *memStore) UpdateStatus(_ context.Context, namespace, name, version string, from, to domain.Status, yankedAt *time.Time, yankReason string) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.updateCalls++
	key := artifactKey(namespace, name, version)
	value := m.artifacts[key]
	if value == nil || value.Status != from {
		return false, nil
	}
	value.Status = to
	value.YankedAt = copyTime(yankedAt)
	value.YankReason = yankReason
	return true, nil
}

func (m *memStore) ListArtifacts(_ context.Context, filter domain.ListFilter) ([]domain.Artifact, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	result := make([]domain.Artifact, 0, len(m.artifacts))
	for _, value := range m.artifacts {
		if filter.NamespacePrefix != "" {
			if len(value.Namespace) < len(filter.NamespacePrefix) || value.Namespace[:len(filter.NamespacePrefix)] != filter.NamespacePrefix {
				continue
			}
		}
		if filter.NamePrefix != "" {
			if len(value.Name) < len(filter.NamePrefix) || value.Name[:len(filter.NamePrefix)] != filter.NamePrefix {
				continue
			}
		}
		if !filter.IncludeYanked && value.Status == domain.StatusYanked {
			continue
		}
		clone := cloneArtifact(value)
		clone.Manifest = nil
		clone.Archive = nil
		result = append(result, *clone)
	}
	sort.Slice(result, func(i, j int) bool {
		if result[i].Namespace != result[j].Namespace {
			return result[i].Namespace < result[j].Namespace
		}
		if result[i].Name != result[j].Name {
			return result[i].Name < result[j].Name
		}
		if !result[i].PublishedAt.Equal(result[j].PublishedAt) {
			return result[i].PublishedAt.After(result[j].PublishedAt)
		}
		return result[i].Version > result[j].Version
	})
	return result, nil
}

func (m *memStore) GetKey(_ context.Context, keyID string) (*domain.Key, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	value := m.keys[keyID]
	if value == nil {
		return nil, domain.ErrNotFound
	}
	return cloneKey(value), nil
}

func (m *memStore) CreateKey(_ context.Context, key *domain.Key) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, exists := m.keys[key.KeyID]; exists {
		return domain.ErrKeyConflict
	}
	m.keys[key.KeyID] = cloneKey(key)
	return nil
}

func (m *memStore) RevokeKey(_ context.Context, keyID string, revokedAt time.Time) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	value := m.keys[keyID]
	if value == nil || value.Status != domain.KeyActive {
		return false, nil
	}
	value.Status = domain.KeyRevoked
	value.RevokedAt = &revokedAt
	return true, nil
}

func (m *memStore) ListKeys(_ context.Context) ([]domain.Key, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	result := make([]domain.Key, 0, len(m.keys))
	for _, value := range m.keys {
		result = append(result, *cloneKey(value))
	}
	sort.Slice(result, func(i, j int) bool { return result[i].KeyID < result[j].KeyID })
	return result, nil
}

func (m *memStore) AppendAudit(_ context.Context, entry *domain.AuditEntry) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.appendAuditErr != nil {
		return m.appendAuditErr
	}
	clone := *entry
	if entry.Detail != nil {
		clone.Detail = make(map[string]any, len(entry.Detail))
		for key, value := range entry.Detail {
			clone.Detail[key] = value
		}
	}
	m.audits = append(m.audits, clone)
	return nil
}

func (m *memStore) auditActions() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	actions := make([]string, len(m.audits))
	for i := range m.audits {
		actions[i] = m.audits[i].Action
	}
	return actions
}

func testServiceWithKeys(keys ...testKey) (*Service, *memStore, map[string]ed25519.PublicKey) {
	store := newMemStore()
	trusted := make(map[string]ed25519.PublicKey, len(keys))
	for _, key := range keys {
		trusted[key.id] = key.pub
	}
	service := NewService(store,
		WithTrustedKeys(trusted),
		WithClock(func() time.Time { return fixedTime }),
	)
	return service, store, trusted
}

func sha256Hex(value []byte) string {
	sum := sha256.Sum256(value)
	return hex.EncodeToString(sum[:])
}

func wantCode(t *testing.T, err error, want error) {
	t.Helper()
	if !errors.Is(err, want) {
		t.Fatalf("error = %v, want %v", err, want)
	}
}

func mustNotError(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

type allowAllAuthorizer struct{}

func (allowAllAuthorizer) Authorize(context.Context, string, string, string, string) error {
	return nil
}

type denyAuthorizer struct {
	deniedAction string
	err          error
	seen         []string
}

func (a *denyAuthorizer) Authorize(_ context.Context, _, action, _, _ string) error {
	a.seen = append(a.seen, action)
	if action == a.deniedAction {
		if a.err != nil {
			return a.err
		}
		return domain.ErrForbidden
	}
	return nil
}

func describeAudit(store *memStore) string {
	store.mu.Lock()
	defer store.mu.Unlock()
	parts := make([]string, len(store.audits))
	for i, entry := range store.audits {
		parts[i] = fmt.Sprintf("%s:%s:%s", entry.Action, entry.Actor, entry.Namespace+"/"+entry.Name+"@"+entry.Version)
	}
	return fmt.Sprint(parts)
}
