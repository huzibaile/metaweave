package retention

import "time"

// Policy 定义各类运维数据的保留期。零值表示禁用该类清理，
// 从而在未配置前绝不删除任何数据。
type Policy struct {
	AuditDays     int
	ExecutionDays int
	OutboxDays    int
	// DocumentDays 清理软删除文档的保留天数；0 表示禁用。
	DocumentDays int
	BatchSize    int
	MaxBatches   int
}

// Report 是一次清理运行的逐类结果。
type Report struct {
	AuditDeleted     int64     `json:"auditDeleted"`
	ExecutionDeleted int64     `json:"executionDeleted"`
	OutboxDeleted    int64     `json:"outboxDeleted"`
	DocumentDeleted  int64     `json:"documentDeleted"`
	AuditCutoff      time.Time `json:"auditCutoff,omitzero"`
	ExecutionCutoff  time.Time `json:"executionCutoff,omitzero"`
	OutboxCutoff     time.Time `json:"outboxCutoff,omitzero"`
	DocumentCutoff   time.Time `json:"documentCutoff,omitzero"`
}

// Total 返回本次删除的记录总数。
func (r Report) Total() int64 {
	return r.AuditDeleted + r.ExecutionDeleted + r.OutboxDeleted + r.DocumentDeleted
}
