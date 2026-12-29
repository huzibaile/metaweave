package dms

import "context"

// Repository 是文档管理树的持久化契约。
type Repository interface {
	// CreateNode 插入节点；父节点名称唯一冲突时返回 ErrConflict。
	CreateNode(ctx context.Context, node *Node) error
	// GetNode 按标识读取节点。
	GetNode(ctx context.Context, id string) (*Node, error)
	// ListNodes 返回全部节点，按层级与顺序排序。
	ListNodes(ctx context.Context) ([]Node, error)
	// NodeChildCount 返回子节点数量。
	NodeChildCount(ctx context.Context, id string) (int, error)
	// DeleteNode 删除空节点。
	DeleteNode(ctx context.Context, id string) error

	// CreateDocument 插入文档。
	CreateDocument(ctx context.Context, doc *Document) error
	// GetDocument 按标识读取文档。
	GetDocument(ctx context.Context, id string) (*Document, error)
	// ListDocuments 按节点列出主归属文档。
	ListDocuments(ctx context.Context, nodeID string) ([]Document, error)
	// ListLinkedDocuments 列出通过引用挂在节点上的文档（Linked=true）。
	ListLinkedDocuments(ctx context.Context, nodeID string) ([]Document, error)
	// CreateDocumentLink 新增文档引用；重复引用返回 ErrConflict。
	CreateDocumentLink(ctx context.Context, link *DocumentLink) error
	// DeleteDocumentLink 移除文档引用；引用不存在返回 ErrNotFound。
	DeleteDocumentLink(ctx context.Context, documentID, nodeID string) error
	// ListDocumentLinks 按引用时间列出文档的全部引用。
	ListDocumentLinks(ctx context.Context, documentID string) ([]DocumentLink, error)
	// CountDocumentLinksByNode 统计以该节点为目标的引用数量，用于删除保护。
	CountDocumentLinksByNode(ctx context.Context, nodeID string) (int, error)
	// ListAllDocuments 列出全部文档，供管理员重建检索索引。
	ListAllDocuments(ctx context.Context) ([]Document, error)
	// SaveDocument 更新文档状态、检出与当前版本等信息。
	SaveDocument(ctx context.Context, doc *Document) error
	// DocumentCount 返回节点下的文档数量。
	DocumentCount(ctx context.Context, nodeID string) (int, error)

	// NextVersionNo 返回文档下一个版本号。
	NextVersionNo(ctx context.Context, documentID string) (int, error)
	// CreateVersion 插入不可变版本记录。
	CreateVersion(ctx context.Context, version *Version) error
	// GetVersion 按文档与版本号读取版本。
	GetVersion(ctx context.Context, documentID string, versionNo int) (*Version, error)
	// ListVersions 按版本号倒序列出文档版本。
	ListVersions(ctx context.Context, documentID string) ([]Version, error)

	// CreateTemplate 插入模板。
	CreateTemplate(ctx context.Context, template *Template) error
	// GetTemplate 按标识读取模板。
	GetTemplate(ctx context.Context, id string) (*Template, error)
	// ListTemplates 列出全部模板。
	ListTemplates(ctx context.Context) ([]Template, error)
	// NextTemplateVersionNo 返回模板下一个版本号。
	NextTemplateVersionNo(ctx context.Context, templateID string) (int, error)
	// CreateTemplateVersion 插入模板版本。
	CreateTemplateVersion(ctx context.Context, version *TemplateVersion) error
	// GetTemplateVersion 读取模板版本。
	GetTemplateVersion(ctx context.Context, templateID string, versionNo int) (*TemplateVersion, error)
	// ListTemplateVersions 按版本号倒序列出模板版本。
	ListTemplateVersions(ctx context.Context, templateID string) ([]TemplateVersion, error)
	// SetTemplateCurrent 更新模板当前版本号。
	SetTemplateCurrent(ctx context.Context, templateID string, versionNo int) error

	// UpsertSearchIndex 以文档为键写入或替换当前版本的检索索引。
	UpsertSearchIndex(ctx context.Context, index *DocumentIndex) error
	// SearchDocuments 按查询返回命中的文档；TSQuery 为空时按标题与正文子串匹配。
	SearchDocuments(ctx context.Context, query SearchQuery) ([]SearchHit, error)

	// RunInTx 在事务中执行 fn，供跨表写入保持原子性。
	RunInTx(ctx context.Context, fn func(ctx context.Context) error) error
}
