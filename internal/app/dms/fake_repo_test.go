package dms_test

import (
	"context"
	"sort"

	domain "github.com/huzibaile/metaweave/internal/domain/dms"
)

// fakeRepo 是内存仓储，语义与 PostgreSQL 实现保持一致，
// 用于在无数据库环境下验证应用服务规则。
type fakeRepo struct {
	nodes     map[string]*domain.Node
	documents map[string]*domain.Document
	versions  map[string][]domain.Version
	templates map[string]*domain.Template
	tplVers   map[string][]domain.TemplateVersion
}

func newFakeRepo() *fakeRepo {
	return &fakeRepo{
		nodes:     make(map[string]*domain.Node),
		documents: make(map[string]*domain.Document),
		versions:  make(map[string][]domain.Version),
		templates: make(map[string]*domain.Template),
		tplVers:   make(map[string][]domain.TemplateVersion),
	}
}

func (r *fakeRepo) RunInTx(_ context.Context, fn func(context.Context) error) error {
	return fn(context.Background())
}

func (r *fakeRepo) CreateNode(_ context.Context, node *domain.Node) error {
	for _, existing := range r.nodes {
		if existing.ParentID == node.ParentID && existing.Name == node.Name {
			return domain.ErrConflict
		}
	}
	clone := *node
	r.nodes[node.ID] = &clone
	return nil
}

func (r *fakeRepo) GetNode(_ context.Context, nodeID string) (*domain.Node, error) {
	node, ok := r.nodes[nodeID]
	if !ok {
		return nil, domain.ErrNotFound
	}
	clone := *node
	return &clone, nil
}

func (r *fakeRepo) ListNodes(_ context.Context) ([]domain.Node, error) {
	out := make([]domain.Node, 0, len(r.nodes))
	for _, node := range r.nodes {
		out = append(out, *node)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Sequence != out[j].Sequence {
			return out[i].Sequence < out[j].Sequence
		}
		return out[i].Name < out[j].Name
	})
	return out, nil
}

func (r *fakeRepo) NodeChildCount(_ context.Context, nodeID string) (int, error) {
	count := 0
	for _, node := range r.nodes {
		if node.ParentID == nodeID {
			count++
		}
	}
	return count, nil
}

func (r *fakeRepo) DeleteNode(_ context.Context, nodeID string) error {
	if _, ok := r.nodes[nodeID]; !ok {
		return domain.ErrNotFound
	}
	delete(r.nodes, nodeID)
	return nil
}

func (r *fakeRepo) CreateDocument(_ context.Context, doc *domain.Document) error {
	for _, existing := range r.documents {
		if existing.NodeID == doc.NodeID && existing.Title == doc.Title {
			return domain.ErrConflict
		}
	}
	clone := *doc
	r.documents[doc.ID] = &clone
	return nil
}

func (r *fakeRepo) GetDocument(_ context.Context, docID string) (*domain.Document, error) {
	doc, ok := r.documents[docID]
	if !ok {
		return nil, domain.ErrNotFound
	}
	clone := *doc
	return &clone, nil
}

func (r *fakeRepo) ListDocuments(_ context.Context, nodeID string) ([]domain.Document, error) {
	out := make([]domain.Document, 0)
	for _, doc := range r.documents {
		if doc.NodeID == nodeID {
			out = append(out, *doc)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt.Before(out[j].CreatedAt) })
	return out, nil
}

func (r *fakeRepo) SaveDocument(_ context.Context, doc *domain.Document) error {
	if _, ok := r.documents[doc.ID]; !ok {
		return domain.ErrNotFound
	}
	clone := *doc
	r.documents[doc.ID] = &clone
	return nil
}

func (r *fakeRepo) DocumentCount(_ context.Context, nodeID string) (int, error) {
	count := 0
	for _, doc := range r.documents {
		if doc.NodeID == nodeID {
			count++
		}
	}
	return count, nil
}

func (r *fakeRepo) NextVersionNo(_ context.Context, documentID string) (int, error) {
	return len(r.versions[documentID]) + 1, nil
}

func (r *fakeRepo) CreateVersion(_ context.Context, version *domain.Version) error {
	list := r.versions[version.DocumentID]
	for _, existing := range list {
		if existing.VersionNo == version.VersionNo {
			return domain.ErrConflict
		}
	}
	r.versions[version.DocumentID] = append(list, *version)
	return nil
}

func (r *fakeRepo) GetVersion(_ context.Context, documentID string, versionNo int) (*domain.Version, error) {
	for _, version := range r.versions[documentID] {
		if version.VersionNo == versionNo {
			clone := version
			return &clone, nil
		}
	}
	return nil, domain.ErrNotFound
}

func (r *fakeRepo) ListVersions(_ context.Context, documentID string) ([]domain.Version, error) {
	list := append([]domain.Version(nil), r.versions[documentID]...)
	sort.Slice(list, func(i, j int) bool { return list[i].VersionNo > list[j].VersionNo })
	return list, nil
}

func (r *fakeRepo) CreateTemplate(_ context.Context, template *domain.Template) error {
	for _, existing := range r.templates {
		if existing.DocType == template.DocType && existing.Name == template.Name {
			return domain.ErrConflict
		}
	}
	clone := *template
	r.templates[template.ID] = &clone
	return nil
}

func (r *fakeRepo) GetTemplate(_ context.Context, templateID string) (*domain.Template, error) {
	template, ok := r.templates[templateID]
	if !ok {
		return nil, domain.ErrNotFound
	}
	clone := *template
	return &clone, nil
}

func (r *fakeRepo) ListTemplates(_ context.Context) ([]domain.Template, error) {
	out := make([]domain.Template, 0, len(r.templates))
	for _, template := range r.templates {
		out = append(out, *template)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

func (r *fakeRepo) NextTemplateVersionNo(_ context.Context, templateID string) (int, error) {
	return len(r.tplVers[templateID]) + 1, nil
}

func (r *fakeRepo) CreateTemplateVersion(_ context.Context, version *domain.TemplateVersion) error {
	list := r.tplVers[version.TemplateID]
	for _, existing := range list {
		if existing.VersionNo == version.VersionNo {
			return domain.ErrConflict
		}
	}
	r.tplVers[version.TemplateID] = append(list, *version)
	return nil
}

func (r *fakeRepo) GetTemplateVersion(_ context.Context, templateID string, versionNo int) (*domain.TemplateVersion, error) {
	for _, version := range r.tplVers[templateID] {
		if version.VersionNo == versionNo {
			clone := version
			return &clone, nil
		}
	}
	return nil, domain.ErrNotFound
}

func (r *fakeRepo) ListTemplateVersions(_ context.Context, templateID string) ([]domain.TemplateVersion, error) {
	list := append([]domain.TemplateVersion(nil), r.tplVers[templateID]...)
	sort.Slice(list, func(i, j int) bool { return list[i].VersionNo > list[j].VersionNo })
	return list, nil
}

func (r *fakeRepo) SetTemplateCurrent(_ context.Context, templateID string, versionNo int) error {
	template, ok := r.templates[templateID]
	if !ok {
		return domain.ErrNotFound
	}
	template.CurrentVersion = versionNo
	return nil
}

// 编译期断言：内存仓储满足领域契约。
var _ domain.Repository = (*fakeRepo)(nil)
