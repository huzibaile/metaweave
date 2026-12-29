-- +goose Up
-- 文档多归属（DEF-052）：dms_document.node_id 仍是唯一归属主节点，
-- dms_document_link 记录同一文档在其他节点上的引用；文档本体、版本、锁与状态全局唯一。
-- ON DELETE RESTRICT 保证仍有引用的节点不会被误删（服务层先返回 node_not_empty）。
CREATE TABLE IF NOT EXISTS dms_document_link (
    document_id TEXT NOT NULL REFERENCES dms_document (id) ON DELETE CASCADE,
    node_id     TEXT NOT NULL REFERENCES dms_node (id) ON DELETE RESTRICT,
    linked_by   TEXT NOT NULL DEFAULT '',
    linked_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (document_id, node_id)
);

CREATE INDEX IF NOT EXISTS dms_document_link_node_idx ON dms_document_link (node_id, linked_at);

-- +goose Down
DROP INDEX IF EXISTS dms_document_link_node_idx;
DROP TABLE IF EXISTS dms_document_link;
