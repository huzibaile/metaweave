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
	// OrgUnitIDs 与 SelfOnly 由数据范围求值注入，不属于调用方可控参数。
	OrgUnitIDs    []string
	SelfPrincipal string
}

// ListResult 是一页记录及其匹配总数。
type ListResult struct {
	Items []Record `json:"items"`
	Total int64    `json:"total"`
}

// AggregateQuery 描述一次受控聚合查询。字段使用逻辑字段 ID，
// 由服务层映射为物理列并校验聚合函数与字段类型。
type AggregateQuery struct {
	Agg     string
	Field   string
	GroupBy string
	Status  *int
	Deleted string
	Filters map[string]string
}

// AggregateRow 是一行聚合结果。Group 为空表示不分组的总计。
type AggregateRow struct {
	Group string       `json:"group,omitempty"`
	Value NumericValue `json:"value"`
}

// NumericValue 是聚合查询返回的十进制 JSON 数字字面量。
// 它在传输链路中不经过 float64，避免金额汇总被二次舍入；
// JSON 输出仍是 number（空值输出 null）。
type NumericValue string

// MarshalJSON 将已校验的十进制字面量原样输出为 JSON number。
func (n NumericValue) MarshalJSON() ([]byte, error) {
	if n == "" {
		return []byte("null"), nil
	}
	return []byte(n), nil
}

// AggregateResult 是聚合查询的完整结果。
type AggregateResult struct {
	Agg   string         `json:"agg"`
	Field string         `json:"field,omitempty"`
	Rows  []AggregateRow `json:"rows"`
	// Truncated 为 true 表示分组数超过上限，rows 只包含前一部分。
	Truncated bool `json:"truncated,omitempty"`
}

// AggregateOptions 是服务校验后的聚合选项。
type AggregateOptions struct {
	Agg     string
	Column  string
	GroupBy string
	Deleted string
	Status  *int
	Filters []ListFilter
	// OrgUnitIDs 与 SelfOnly 由数据范围求值注入。
	OrgUnitIDs    []string
	SelfPrincipal string
}
