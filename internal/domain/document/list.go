package document

// ListQuery 是列表接口的原始查询参数，由 HTTP 层解析后交给服务校验。
type ListQuery struct {
	// Limit 是一页的记录数；0 表示使用默认值，超过上限会被截断。
	Limit int
	// Offset 是跳过的记录数。
	Offset int
	// Sort 是排序键，可加 "-" 前缀表示降序，例如 "-created_at"。
	Sort string
	// Status 非空时按文档状态过滤（0 草稿、1 已提交、2 已取消）。
	Status *int
	// Deleted 控制已删除记录的可见性："exclude"（默认）、"include"、"only"。
	Deleted string
	// Filters 是字段逻辑 ID 到等值匹配值的映射。
	Filters map[string]string
}

// ListFilter 是对一个物理 JSONB 列的等值过滤。
type ListFilter struct {
	Column string
	Value  string
}

// ListOptions 是服务校验后的列表查询选项，交给仓储执行。
type ListOptions struct {
	Limit   int
	Offset  int
	Sort    string
	Desc    bool
	Status  *int
	Deleted string
	Filters []ListFilter
}

// ListResult 是一页记录及其匹配总数。
type ListResult struct {
	Items []Record `json:"items"`
	Total int64    `json:"total"`
}
