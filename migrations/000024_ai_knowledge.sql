-- +goose Up
-- +goose StatementBegin
-- AI 知识库切片。embedding 使用 REAL[] 而非 pgvector，
-- 以便在未安装扩展的国产化 PostgreSQL 上部署；检索阶段按
-- 资源/组织/创建人过滤后在应用层计算余弦相似度。
CREATE TABLE IF NOT EXISTS mw_ai_knowledge_chunk (
    id          UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    resource_id UUID NOT NULL,
    document_id TEXT NOT NULL,
    table_name  TEXT NOT NULL,
    chunk_index INTEGER NOT NULL CHECK (chunk_index >= 0),
    content     TEXT NOT NULL,
    embedding   REAL[] NOT NULL,
    org_unit_id UUID,
    created_by  TEXT NOT NULL DEFAULT '',
    updated_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (resource_id, document_id, chunk_index)
);
CREATE INDEX IF NOT EXISTS mw_ai_knowledge_resource_idx
    ON mw_ai_knowledge_chunk (resource_id);
CREATE INDEX IF NOT EXISTS mw_ai_knowledge_org_idx
    ON mw_ai_knowledge_chunk (org_unit_id);
CREATE INDEX IF NOT EXISTS mw_ai_knowledge_creator_idx
    ON mw_ai_knowledge_chunk (created_by);
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP TABLE IF EXISTS mw_ai_knowledge_chunk;
-- +goose StatementEnd
