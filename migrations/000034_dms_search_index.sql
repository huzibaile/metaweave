-- +goose Up
-- 文档全文检索（DEF-051）：每份文档只保留当前版本的提取正文与词元向量。
-- search_vector 由应用层按「ASCII 词元 + 中文二元组」切词后写入，这里只做持久化与 GIN 索引；
-- 版本一致性由 version_no 与 dms_document.current_version_no 联合判定，旧版本索引永远不会被命中。
CREATE TABLE dms_search_index (
    document_id  TEXT PRIMARY KEY REFERENCES dms_document (id) ON DELETE CASCADE,
    version_no   INTEGER NOT NULL,
    sha256       TEXT NOT NULL DEFAULT '',
    index_status TEXT NOT NULL CHECK (index_status IN ('ok', 'empty', 'unsupported', 'failed')),
    content_text TEXT NOT NULL DEFAULT '',
    search_vector tsvector NOT NULL DEFAULT ''::tsvector,
    indexed_at   TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX dms_search_index_vector_gin ON dms_search_index USING GIN (search_vector);

-- +goose Down
DROP INDEX IF EXISTS dms_search_index_vector_gin;
DROP TABLE IF EXISTS dms_search_index;
