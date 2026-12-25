package dms_test

import (
	"context"
	"sort"
	"strings"
	"unicode"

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
	indexes   map[string]*domain.DocumentIndex
	links     map[string]domain.DocumentLink
}

func newFakeRepo() *fakeRepo {
	return &fakeRepo{
		nodes:     make(map[string]*domain.Node),
		documents: make(map[string]*domain.Document),
		versions:  make(map[string][]domain.Version),
		templates: make(map[string]*domain.Template),
		tplVers:   make(map[string][]domain.TemplateVersion),
		indexes:   make(map[string]*domain.DocumentIndex),
		links:     make(map[string]domain.DocumentLink),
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

func linkKey(documentID, nodeID string) string { return documentID + "\x00" + nodeID }

func (r *fakeRepo) ListLinkedDocuments(_ context.Context, nodeID string) ([]domain.Document, error) {
	links := make([]domain.DocumentLink, 0)
	for _, link := range r.links {
		if link.NodeID == nodeID {
			links = append(links, link)
		}
	}
	sort.Slice(links, func(i, j int) bool {
		if !links[i].LinkedAt.Equal(links[j].LinkedAt) {
			return links[i].LinkedAt.Before(links[j].LinkedAt)
		}
		return links[i].DocumentID < links[j].DocumentID
	})
	out := make([]domain.Document, 0, len(links))
	for _, link := range links {
		doc, ok := r.documents[link.DocumentID]
		if !ok {
			continue
		}
		clone := *doc
		clone.Linked = true
		out = append(out, clone)
	}
	return out, nil
}

func (r *fakeRepo) CreateDocumentLink(_ context.Context, link *domain.DocumentLink) error {
	if _, ok := r.documents[link.DocumentID]; !ok {
		return domain.ErrNotFound
	}
	if _, ok := r.nodes[link.NodeID]; !ok {
		return domain.ErrNotFound
	}
	key := linkKey(link.DocumentID, link.NodeID)
	if _, exists := r.links[key]; exists {
		return domain.ErrConflict
	}
	r.links[key] = *link
	return nil
}

func (r *fakeRepo) DeleteDocumentLink(_ context.Context, documentID, nodeID string) error {
	key := linkKey(documentID, nodeID)
	if _, ok := r.links[key]; !ok {
		return domain.ErrNotFound
	}
	delete(r.links, key)
	return nil
}

func (r *fakeRepo) ListDocumentLinks(_ context.Context, documentID string) ([]domain.DocumentLink, error) {
	out := make([]domain.DocumentLink, 0)
	for _, link := range r.links {
		if link.DocumentID == documentID {
			out = append(out, link)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].LinkedAt.Equal(out[j].LinkedAt) {
			return out[i].LinkedAt.Before(out[j].LinkedAt)
		}
		return out[i].NodeID < out[j].NodeID
	})
	return out, nil
}

func (r *fakeRepo) CountDocumentLinksByNode(_ context.Context, nodeID string) (int, error) {
	count := 0
	for _, link := range r.links {
		if link.NodeID == nodeID {
			count++
		}
	}
	return count, nil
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

func (r *fakeRepo) ListAllDocuments(_ context.Context) ([]domain.Document, error) {
	out := make([]domain.Document, 0, len(r.documents))
	for _, doc := range r.documents {
		out = append(out, *doc)
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].CreatedAt.Equal(out[j].CreatedAt) {
			return out[i].CreatedAt.Before(out[j].CreatedAt)
		}
		return out[i].ID < out[j].ID
	})
	return out, nil
}

func (r *fakeRepo) UpsertSearchIndex(_ context.Context, index *domain.DocumentIndex) error {
	if _, ok := r.documents[index.DocumentID]; !ok {
		return domain.ErrNotFound
	}
	clone := *index
	clone.Tokens = append([]string(nil), index.Tokens...)
	r.indexes[index.DocumentID] = &clone
	return nil
}

// SearchDocuments 用与 PostgreSQL 仓储相同的词元规则在内存中模拟检索：
// 标题子串命中，或当前版本索引的正文子串/全部词元（拉丁前缀、汉字二元组）命中。
func (r *fakeRepo) SearchDocuments(_ context.Context, query domain.SearchQuery) ([]domain.SearchHit, error) {
	type candidate struct {
		hit        domain.SearchHit
		titleMatch bool
		rank       int
	}
	needle := query.Normalized
	terms := []string(nil)
	if query.TSQuery != "" {
		terms = domain.TokenizeSearchText(query.Raw)
	}
	candidates := make([]candidate, 0)
	for _, doc := range r.documents {
		index, indexed := r.indexes[doc.ID]
		current := indexed && index.VersionNo == doc.CurrentVersion && doc.CurrentVersion > 0
		titleMatch := needle != "" && strings.Contains(strings.ToLower(doc.Title), needle)
		contentMatch := false
		rank := 0
		if current && index.Status == domain.IndexOK {
			contentLower := strings.ToLower(index.ContentText)
			if len(terms) == 0 {
				contentMatch = needle != "" && strings.Contains(contentLower, needle)
			} else {
				matched := 0
				for _, term := range terms {
					for _, token := range index.Tokens {
						if isHanTerm(term) {
							if token == term {
								matched++
								break
							}
						} else if strings.HasPrefix(token, term) {
							matched++
							break
						}
					}
				}
				contentMatch = matched == len(terms)
				if contentMatch {
					rank = matched + strings.Count(contentLower, needle)
				}
			}
		}
		if !titleMatch && !contentMatch {
			continue
		}
		hit := domain.SearchHit{
			DocumentID:     doc.ID,
			NodeID:         doc.NodeID,
			Title:          doc.Title,
			DocType:        doc.DocType,
			State:          doc.State,
			CurrentVersion: doc.CurrentVersion,
			UpdatedAt:      doc.UpdatedAt,
		}
		if node, ok := r.nodes[doc.NodeID]; ok {
			hit.NodeName = node.Name
		}
		if current {
			hit.ContentText = index.ContentText
			hit.IndexStatus = index.Status
		}
		candidates = append(candidates, candidate{hit: hit, titleMatch: titleMatch, rank: rank})
	}
	sort.SliceStable(candidates, func(i, j int) bool {
		if candidates[i].titleMatch != candidates[j].titleMatch {
			return candidates[i].titleMatch
		}
		if candidates[i].rank != candidates[j].rank {
			return candidates[i].rank > candidates[j].rank
		}
		if !candidates[i].hit.UpdatedAt.Equal(candidates[j].hit.UpdatedAt) {
			return candidates[i].hit.UpdatedAt.After(candidates[j].hit.UpdatedAt)
		}
		return candidates[i].hit.DocumentID < candidates[j].hit.DocumentID
	})
	limit := query.Limit
	if limit <= 0 || limit > len(candidates) {
		limit = len(candidates)
	}
	hits := make([]domain.SearchHit, 0, limit)
	for i := 0; i < limit; i++ {
		hits = append(hits, candidates[i].hit)
	}
	return hits, nil
}

func isHanTerm(term string) bool {
	if term == "" {
		return false
	}
	for _, r := range term {
		if !unicode.Is(unicode.Han, r) {
			return false
		}
	}
	return true
}

// 编译期断言：内存仓储满足领域契约。
var _ domain.Repository = (*fakeRepo)(nil)
