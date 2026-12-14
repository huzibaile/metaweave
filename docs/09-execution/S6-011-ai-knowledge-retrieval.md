# S6-011 AI 知识检索（RAG）

- 状态：已实现（RAG 部分；DEF-042 工具执行与告警仍未关闭）
- 关联需求：AI-001
- 关联决策：ADR-048

## 1. 范围

在受控 AI 动作内增加“按主体权限检索业务文档并注入上下文”的能力。动作定义通过 `tools: ["knowledge"]` 与 `resourceId` 启用；未配置 embedding 或未声明工具时行为不变。

不包含：前端知识库管理、文档重建索引接口、工具调用循环、ANN 向量索引。动作 `tools` 当前仅允许 `knowledge`，未知工具在注册时被拒绝；`create_draft` 等写工具尚未开放。

## 2. 数据与检索

- 迁移 `migrations/000024_ai_knowledge.sql`、`000025_ai_knowledge_field_permissions.sql`：`mw_ai_knowledge_chunk`，向量列为 `REAL[]`，权限列为 `TEXT[]`，唯一键 `(resource_id, document_id, chunk_index)`。
- 切片：按字段提取字符串值，格式 `字段逻辑ID: 内容`；每字段 800 字符一片，相邻重叠 120 字符；切片记录该字段的 `ReadPermission`。
- 索引：文档创建/更新/恢复/取消归档后重建；删除/归档/软删除时移除。索引失败不影响文档写入。
- 检索：`document.read` 决策 → 数据范围过滤 → 字段读权限逐片过滤 → 取最近 200 个候选 → 余弦排序 → Top-K（默认 5，最大 20）。字段判定失败按拒绝处理。
- 引用：命中文档 ID 去重后写入 `Invocation.Citations`；系统提示中以 `[1] 文档 <id>: <片段>` 注入，并要求正文标注编号。

## 3. 配置

国产 CPU/操作系统构建、embedding 服务对比与联调步骤见 [AI 向量化与国产化部署](../05-operations/ai-embedding-and-domestic-deployment.md)。

```bash
# 任一 OpenAI 兼容 /embeddings 服务
METAWEAVE_AI_EMBEDDING_BASE_URL=https://api.siliconflow.cn/v1
METAWEAVE_AI_EMBEDDING_API_KEY=sk-...
METAWEAVE_AI_EMBEDDING_MODEL=BAAI/bge-m3
METAWEAVE_AI_EMBEDDING_DIM=1024
METAWEAVE_AI_EMBEDDING_TIMEOUT=20s
```

`BASE_URL` 与 `MODEL` 必须同时设置；`DIM` 必须在 64–4096 之间且与模型输出一致，否则调用失败而不是写入错误维度。

动作定义示例：

```json
{
  "name": "ticket.answer",
  "resourceId": "<业务资源 UUID>",
  "permission": "ai.invoke",
  "tools": ["knowledge"],
  "inputSchema": {"type": "object", "required": ["question"], "properties": {"question": {"type": "string"}}},
  "outputSchema": {"type": "object", "required": ["answer"], "properties": {"answer": {"type": "string"}}}
}
```

## 4. 测试证据

- `go test ./internal/app/knowledge`：切片数量/元数据、空文本删除、self 范围过滤、字段权限拒绝、禁止时不对查询向量化、org 范围缺失拒绝。
- `go test ./internal/app/ai -run TestInvokeInject|TestInvokeStops`：知识注入系统提示、引用写入、检索拒绝时网关不被调用。
- `go test ./internal/adapter/ai/embedding`：鉴权头、顺序、维度校验、提供方错误、注册表选择与未知提供方拒绝。
- `go test -tags=integration ./internal/adapter/postgres/integration -run TestKnowledgeChunksFilterAndReplace`：向量往返、组织/创建人过滤、替换清理。
- `make check` 与全量集成测试通过。
- 指标：`metaweave_ai_knowledge_index_total{result}`、`metaweave_ai_knowledge_retrieval_total{result}`；告警规则见 `deploy/test-env/alert-rules.yml`（索引/检索错误持续 10 分钟）。

## 5. 提供方扩展点

适配层 `internal/adapter/ai/embedding` 以注册表隔离厂商差异：

```go
embedder, err := embedding.New(embedding.Config{
    Provider: "openai", // 为空时默认 openai
    BaseURL:  "https://api.siliconflow.cn/v1",
    Model:    "BAAI/bge-m3",
    Dim:      1024,
})
```

- 已注册：`openai`、`openai-compatible`（同一 OpenAI 兼容工厂）。
- 新增厂商：实现 `Embed(ctx, texts)`、`Dimension()`、`Model()`，在适配层 `Register("vendor", factory)`；若为独立包，在 `main` 增加空白导入。知识服务只依赖 `Embedder` 端口，不需要改动。
- 启动期校验：未知 `METAWEAVE_AI_EMBEDDING_PROVIDER`、缺少 Base URL/模型、维度非正数都会直接失败，避免运行期静默降级。
- 选型未冻结，登记为 DEF-047；确定后补真实凭据、维度和端到端验收即可接入。

## 6. 边界与后续

- 候选集上限 200，未做 ANN；大知识库需评估 pgvector 或外部向量库。
- 字段权限按切片整片过滤：同片多字段时只要一个字段被拒就丢弃整片，可能损失可读内容。
- 建索引是写入后的同步调用，embedding 故障时索引滞后且当前没有管理端重建入口；后续补重建任务与指标。
- 工具执行（`create_draft` 等白名单、参数范围、循环上限）与检索/降级告警仍未实现，DEF-042 保持开启。
