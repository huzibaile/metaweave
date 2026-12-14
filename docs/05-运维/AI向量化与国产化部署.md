# AI 向量化与国产化部署指南

本文说明在国产 CPU/操作系统上部署 MetaWeave，并为 RAG 选择、配置 embedding 服务。架构背景见 ADR-048，功能语义见 S6-011。

## 1. 部署前提

- Go 1.22+ 构建的单一静态二进制；`CGO_ENABLED=0` 即可，无 C 库依赖。
- PostgreSQL 13+（建议 16），**不需要 pgvector** 或任何向量数据库。
- 出站访问所选 embedding 服务的 HTTPS 端点；离线环境可使用本地 Ollama。
- 已验证路径：Linux/arm64 与 Linux/amd64 交叉编译；麒麟、统信等发行版只需 glibc 兼容的内核与 systemd（静态二进制不依赖发行版库）。

## 2. 构建

```bash
# 鲲鹏/飞腾等 arm64
CGO_ENABLED=0 GOOS=linux GOARCH=arm64 \
  go build -trimpath -ldflags "-s -w -X main.version=$VERSION" -o metaweave ./cmd/metaweave

# 海光/兆芯等 amd64
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 \
  go build -trimpath -ldflags "-s -w -X main.version=$VERSION" -o metaweave ./cmd/metaweave
```

`file metaweave` 应显示 `statically linked`。部署后先访问 `/readyz` 确认数据库迁移与连接池就绪。

## 3. Embedding 服务选择

| 服务 | 接入方式 | 维度 | 适用场景 | 注意 |
| --- | --- | --- | --- | --- |
| 硅基流动 SiliconFlow | OpenAI 兼容 `/v1/embeddings`，模型 `BAAI/bge-m3` | 1024 | 测试与小规模生产，中文效果好，按量计费且有试用额度 | 需 API Key；价格与额度以官网为准 |
| 阿里云百炼 | DashScope 兼容模式 `/compatible-mode/v1`，`text-embedding-v3` | 1024（可配） | 已有阿里云账号、国内网络稳定 | 维度必须与 `METAWEAVE_AI_EMBEDDING_DIM` 一致 |
| 智谱开放平台 | OpenAI 兼容 `/api/paas/v4`，`embedding-3` | 以文档为准（常见 2048） | 已有智谱账号 | 维度不一致会在写入时报错 |
| 本地 Ollama | `http://127.0.0.1:11434/v1`，模型 `bge-m3` | 1024 | 内网/离线、敏感数据不出域 | 需自行准备 CPU/GPU 资源 |

Kimi（Moonshot）目前只提供对话/生成，不提供 embedding；OpenCode 是编码代理，不是 embedding 服务。二者都不能直接用于本文配置。

> **数据分级**：索引会把文档文本发送到 embedding 服务。当前平台未按资源数据分级自动选择提供方；部署方必须按数据敏感度选择外部或本地服务，敏感数据优先使用内网 Ollama，并在网络层限制出站目的地。

## 4. 配置与启动

```bash
export METAWEAVE_DATABASE_URL='postgresql://metaweave:***@127.0.0.1:5432/metaweave?sslmode=disable'
export METAWEAVE_AI_EMBEDDING_PROVIDER='openai'
export METAWEAVE_AI_EMBEDDING_BASE_URL='https://api.siliconflow.cn/v1'
export METAWEAVE_AI_EMBEDDING_API_KEY='sk-...'
export METAWEAVE_AI_EMBEDDING_MODEL='BAAI/bge-m3'
export METAWEAVE_AI_EMBEDDING_DIM='1024'
export METAWEAVE_AI_EMBEDDING_TIMEOUT='20s'
./metaweave
```

启动日志出现 `ai knowledge retrieval enabled` 表示 RAG 已启用。未配置时文档写入与 AI 动作仍可用，只是不检索知识。

先用 curl 验证提供方与维度：

```bash
curl -sS "$METAWEAVE_AI_EMBEDDING_BASE_URL/embeddings" \
  -H "Authorization: Bearer $METAWEAVE_AI_EMBEDDING_API_KEY" \
  -H 'Content-Type: application/json' \
  -d "{\"model\":\"$METAWEAVE_AI_EMBEDDING_MODEL\",\"input\":[\"打印机卡纸\"]}" \
  | python3 -c 'import json,sys; d=json.load(sys.stdin); print(len(d["data"][0]["embedding"]))'
```

输出维度必须等于 `METAWEAVE_AI_EMBEDDING_DIM`。

`METAWEAVE_AI_EMBEDDING_PROVIDER` 默认 `openai`（OpenAI 兼容接口，适配表中全部服务均走该工厂，包括本地 Ollama）。新增厂商实现 `Embed`/`Dimension`/`Model` 后注册到 `internal/adapter/ai/embedding`，不需要改知识服务或 AI 服务接线。

## 5. 验证 RAG

1. 通过文档 API 创建一条含文本字段的记录；文档服务会同步写入切片。
2. 查看 `/metrics`：`metaweave_ai_knowledge_index_total{result="success"}` 增长；失败时看 `result="error"` 与告警 `MetaweaveAIKnowledgeIndexErrors`。
3. 注册/更新 AI 动作，声明 `tools: ["knowledge"]` 且 `resourceId` 指向该资源。
4. 调用 `POST /ai/actions/{name}/invoke`，响应中的 `citations` 应只包含调用者有权读取的文档 ID。
5. 用不同主体（`self`/`org` 范围）重复调用，确认引用集合随权限收窄。

## 6. 容量与限制

- 检索每次取资源内最近 200 个切片做精确余弦；适合万级以内切片。更大规模需评估 pgvector 或外部向量库（新 ADR）。
- 建索引在文档写入后同步执行，会增加写入延迟；embedding 服务超时会拖慢写入，建议设置 10–30s 超时并监控索引错误。
- 当前没有管理端“重建全部索引”接口；文档更新或重新保存会重建该文档切片。
