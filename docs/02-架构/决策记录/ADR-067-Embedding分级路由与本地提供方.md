# ADR-067：Embedding 分级路由与本地提供方（DEF-047）

- 状态：已接受（可运行默认方案；生产采购、凭据与容量需按部署环境落实）
- 日期：2026-12-20
- 决策者：架构负责人、安全负责人、运维负责人
- 关联：[S9-013 DEF-047 实施记录](../../09-实施/S9-013-DEF-047-Embedding分级路由与本地提供方.md)、[S6-011 知识检索 RAG](../../09-实施/S6-011-AI知识检索RAG.md)、[ADR-048 知识检索与国产化向量存储](ADR-048-AI知识检索与国产化向量存储.md)、[AI 向量化与国产化部署](../../05-运维/AI向量化与国产化部署.md)（旧版单提供方说明，本文给出路由增量）、[暂缓工作登记册](../../00-治理/暂缓工作登记册.md) DEF-047

## 背景

DEF-047 要求在冻结 embedding 提供方、模型版本与维度的同时，解决“哪些数据可以发给谁”的生产问题。旧实现只有一个 `METAWEAVE_AI_EMBEDDING_*` 单提供方配置，`knowledge.Service` 直接 `Embed(ctx, texts)`，无法在执行时区分公开、内部与敏感数据；运维若要接外部服务，只能靠约定或网络策略保证敏感内容不出域。知识切片（`ChunkSize=800`、重叠 120 个字符）中可能同时包含组织内部资料，不能把资源级分级留给调用方“自觉选择”。

本决策交付一个**向后兼容的默认路由方案**：不配置路由时旧单提供方行为不变；配置路由后，按显式数据分级选择合规提供方，敏感/内部数据默认只能到本机，外部提供方默认只接收公开数据；全部失败、限流、重试、熔断和向量校验都在适配层内完成，不改变知识 RAG 的权限过滤、切片与检索排序语义。

## 决策

### 1. 兼容旧接口，增加显式分级入口

1. 既有 `embedding.New(Config) (Embedder, error)`、`Config`、`Register`/`Factory`、`Client`、知识服务的 `Embedder` 接口保持不变。
2. 新增 `embedding.NewRouter(RouterConfig, ...RouterOption) (*Router, error)`。`Router` 实现旧接口 `Embed(ctx, texts)`、`Dimension()`、`Model()`，因此可直接传给知识服务；`Embed` 等价于用默认分级调用 `EmbedClass`。
3. 新增可选扩展接口 `embedding.ClassifiedEmbedder`：
   `EmbedClass(ctx context.Context, texts []string, dataClass string) ([][]float32, error)`。
   `dataClass` 只接受 `public`、`internal`、`sensitive`（忽略首尾空白和大小写）；未知分级在发出任何 HTTP 请求之前拒绝。
4. 知识服务新增可选 `knowledge.WithDataClassResolver(func(ctx context.Context, resourceID string) string)`。配置了解析器且底层 embedder 实现 `ClassifiedEmbedder` 时，`IndexDocument` 与 `Retrieve` 分别按**同一个资源级分级**调用 `EmbedClass`；解析器返回空字符串、未配置解析器或底层不是 `ClassifiedEmbedder` 时，继续走旧 `Embed(ctx, texts)`，行为与变更前一致。未知分级原样进入路由并被拒绝，不静默回退到旧 `Embed`。
5. 新增 `embedding.NewFromEnv(lookup)`、`embedding.ConfigFromEnv(lookup)`、`embedding.NewFromConfig(cfg, opts...)` 与 `embedding.RouterConfigFromConfig(cfg)`。`NewFromConfig`/`NewFromEnv` 接受可选 `RouterOption`（如 `WithMetrics(registry)`），旧单提供方路径忽略这些选项。`NewFromConfig(nil)` 返回 `(nil, nil)`，与 `main` 的“未配置即关闭”判断兼容。

### 2. 分级与提供方默认权限

| 分级 | 含义 | 默认允许的提供方 |
| --- | --- | --- |
| `public` | 已批准公开的数据 | 本机与外部均可 |
| `internal` | 组织内部数据 | 仅本机提供方；外部提供方需显式在 `allowedDataClasses` 授予 |
| `sensitive` | 最敏感数据 | 仅本机提供方；非回环外部提供方即使显式配置也必须额外设置全局 `AllowExternalSensitive=true`（env `METAWEAVE_AI_EMBEDDING_ALLOW_EXTERNAL_SENSITIVE=true`）且 `https`，否则**启动失败** |

- **本机判定**只按配置的 `baseUrl` 主机名：`localhost`、`*.localhost`、IPv4/IPv6 回环地址（如 `127.0.0.1`、`[::1]`）。不解析 DNS，不把内网私有 IP 当作回环；`http://192.168.x.x` 默认只允许 `public`。
- 提供方没有配置 `allowedDataClasses` 时：本机默认 `public/internal/sensitive` 全允许；非本机默认只有 `public`。
- `allowedDataClasses` 显式配置为子集或超集时以配置为准（除上述非本机 `sensitive` 的硬闸门）；不是任意 `public` 配置都能外发，必须该提供方的允许集合包含当前分级。
- 任何失败回退只会在**同一分级**的合规候选中进行；不允许为了“成功”把 `sensitive` 请求改发到只允许 `public` 的外部提供方。没有任何启用且允许该分级的提供方时返回 `ErrNoEligibleProvider`（`errors.Is`）。
- 默认分级：`RouterConfig.DefaultDataClass` 为空时取 `internal`；env 优先 `METAWEAVE_AI_EMBEDDING_DEFAULT_DATA_CLASS`，否则兼容顶层 `METAWEAVE_DATA_CLASSIFICATION`，仍为空则为 `internal`。配置的默认分级在研究启动时必须至少有一个可用候选，否则启动报错。

### 3. 候选排序、回退与向量空间

1. 每个分级把允许它的已启用提供方按 `priority` **降序**稳定排序；`priority` 相同按配置顺序。每个批次依次尝试，单候选失败（超时、5xx、429、网络、4xx 响应、维度/数量/索引/解码校验失败）后切到下一个合规候选。调用方主动取消或截止时间到达时立即返回 `ctx` 错误，不归咎提供方、不继续回退。
2. **同一向量空间才可回退**：每个分级由最高优先级的合规提供方钉住 `embeddingSpace + "@" + dim`（`embeddingSpace` 默认等于模型名）。只有相同空间的其他合规提供方才进入该分级的候选；不同空间的提供方不参与该分级回退，并在 `Snapshot().Classes[class].IgnoredDifferentSpace` 与启动/探针结果中可见。原因：不同模型的向量不可比较，静默混写会让已有切片和查询不可检索。
3. 因此可以用完全相同模型或显式声明同一 `embeddingSpace`（且维度一致）的内外部提供方做公开数据回退；若外部模型与本地模型空间不同，则公开数据只走外部，本地不充当其回退（内部/敏感仍只走本地）。`Router.Model()`/`Dimension()` 报告默认分级主候选的模型/维度；不同分级可以有不同的向量空间，探针按实际调用分级报告。
4. 提供方 `enabled` 必须显式 `true` 才会启用；env 路由里省略时默认 `true`，程序化 `ProviderConfig` 零值为 `false`，避免意外把未审核的外部提供方拉入候选。

### 4. 生产健壮性

| 能力 | 行为与默认值 |
| --- | --- |
| 超时 | 每次向提供方的 HTTP 尝试 `context.WithTimeout(provider.Timeout)`；env 路由默认 `20s`（允许 `1s`–`2m`）；排队/限流等待只受调用方 context 约束，不计入单次 HTTP 超时 |
| 重试 | 每次尝试重新申请限流令牌与并发许可；仅对 `429`、`5xx`、网络错误、提供方超时做重试，指数退避从 `RetryBaseDelay=100ms` 翻倍至 `RetryMaxDelay=1s`（可通过 `RouterConfig` 调整或测试注入短值）；`4xx`（除 429）、维度/数量/索引/解码错误不重试但会直接回退下一个候选。env 默认 `maxRetries=1`（范围 `0`–`5`）。`Retry-After` 头会被解析但不作为等待依据 |
| 限流 | 每提供方独立进程内滑动窗口，窗口默认 `1m`，env `rpm` 默认 `600`（`0` 表示不限，范围 `0`–`60000`）；额满时等待最早请求滑出窗口，等待可被调用方 context 取消且不消耗配额；不返回 429 给上层、不直接丢弃 |
| 并发 | 每提供方独立 `chan struct{}` 信号量，env `maxConcurrency` 默认 `4`（`1`–`256`），限制同时在途 HTTP 请求（含重试），不跨提供方共享 |
| 熔断/恢复 | 每提供方连续最终失败达到 `failureThreshold`（默认 `3`）后打开，`cooldown`（默认 `30s`）内直接跳过不发 HTTP；冷却到期只放行一个半开探测请求，成功则清零恢复，失败立即重新计时打开。限流等待/调用方取消不记提供方失败；半开探测遇调用方取消会释放探测名额。重试都失败只计一次最终失败 |
| 输入/批次限制 | 默认单批最多 `32` 条、单条最多 `64 KiB`、单批合计最多 `1 MiB`；超过单条/总量上限返回 `ErrInputTooLarge`（不回退、错误中只含索引与字节数，不含正文），批次按原输入顺序切分并拼接结果；空输入直接返回空切片且不访问提供方。可通过 `RouterConfig.Limits` 调整 |
| 响应校验 | 复用旧客户端的严格校验：返回向量数量必须等于本批输入数、索引必须在范围内且不重复、每个向量非空且维度等于配置 `dim`；错误分类脱敏后进入回退 |
| 可观测 | 可选 `WithMetrics(registry)` 登记到既有 `internal/platform/metrics.Registry`；另有 `Router.Snapshot()` 直接返回计数/状态（不含密钥、正文、错误正文）。不传 registry 时计数仍可在 Snapshot 读取 |
| 健康检查 | 不新增 HTTP 管理端点（避免改 `handler.go`）；新增 `cmd/metaweave-embedding-probe` 真实调用配置的 embedder，返回单行 JSON 状态与延迟；运行态健康看 `Snapshot()` 的 `CircuitOpen`、`ConsecutiveFailures`、`CooldownUntil` 及各计数。探针可按 cron/部署后脚本运行，非零退出用于告警 |

**错误脱敏**：`RouterError` 只包含数据分级、提供方名、错误类别 `Kind`、HTTP 状态码和尝试次数；不包含文本、响应正文、请求头或 API key。`ErrNoEligibleProvider`/`ErrInvalidDataClass`/`ErrInputTooLarge` 也不回显输入正文。旧单提供方 `Client` 为了兼容仍返回带截断响应正文的 `HTTPError`；探针 CLI 对 `HTTPError` 仅输出状态码，不打印正文。

### 5. 指标

通过 `embedding.WithMetrics(registry)`（`NewFromConfig`/`NewFromEnv`/`NewRouter` 均可传）登记：

- `metaweave_ai_embedding_requests_total{data_class,result}`：路由调用次数（成功/失败）；
- `metaweave_ai_embedding_attempts_total{provider,model,data_class,result}`：每次提供方 HTTP 尝试（含重试、成功/error）；
- `metaweave_ai_embedding_attempt_duration_seconds{provider}`：尝试延迟直方图（含排队前的提供方调用耗时，从获得并发许可后计时）；
- `metaweave_ai_embedding_fallbacks_total{data_class}`：批次内切换到下一个合规候选或跳过熔断候选的次数；
- `metaweave_ai_embedding_circuit_open{provider}`：熔断冷却中为 1，否则 0（可被清理/重连后的首次读取计算）；
- `metaweave_ai_embedding_circuit_skips_total{provider}`：因熔断打开而跳过提供方的次数。

`Snapshot()` 则按提供方给出 `attempts`、`successes`、`failures`、`retries`、`circuitSkips`，按分级给出 `candidates`、`embeddingSpace`、`dimension`、`model`、`ignoredDifferentSpace`，以及全局 `requests`、`failures`、`fallbacks`。输入参数错误（如未知分级）计为请求失败的错误返回但不增加提供方请求/尝试计数。

### 6. 配置与接线

**env 路由形态**（`METAWEAVE_AI_EMBEDDING_PROVIDER=router` 可省略，只要设置 `ROUTES`；两者同时出现时 `PROVIDER` 必须为 `router`）：

- `METAWEAVE_AI_EMBEDDING_ROUTES`：JSON 数组（别名为 `METAWEAVE_AI_EMBEDDING_PROVIDERS`；两者同时存在且值不同报错）。
- 每个元素字段：`name`（必填，大小写不敏感唯一）、`provider`（默认 `openai`，已注册：`openai`、`openai-compatible`、`ollama`；未知名称启动失败）、`baseUrl`（必填，绝对 http/https，需包含版本路径如 Ollama 的 `/v1`）、`model`（必填）、`dim`（必填，env 范围 `64`–`4096`，须与模型输出一致）、`apiKey` 或 `apiKeyEnv`（互斥，优先使用并推荐 `apiKeyEnv`；引用的 env 为空/未设置时启动失败）、`embeddingSpace`（默认 `model`）、`timeout`（默认 `20s`）、`maxRetries`（默认 `1`）、`rpm`（默认 `600`）、`maxConcurrency`（默认 `4`）、`failureThreshold`（默认 `3`）、`cooldown`（默认 `30s`）、`priority`（默认 `0`，大者先）、`enabled`（默认 `true`）、`allowedDataClasses`（默认按本机/非本机规则）。
- 设置 `ROUTES` 时不能再混用旧的 `BASE_URL/MODEL/API_KEY/DIM/TIMEOUT` 单提供方变量，启动错误会指明冲突变量（避免“以为改了路由实际还在用旧配置”）。旧的单提供方变量形态（`PROVIDER` 非 `router`、`BASE_URL`+`MODEL` 等）完全保持原语义与默认值；`PROVIDER=router` 未配 `ROUTES` 明确报错。
- `METAWEAVE_AI_EMBEDDING_DEFAULT_DATA_CLASS`（优先）/`METAWEAVE_DATA_CLASSIFICATION`（兼容顶层分类）：默认 `internal`；`METAWEAVE_AI_EMBEDDING_ALLOW_EXTERNAL_SENSITIVE=true` 只在显式接受外发敏感数据时使用，默认关闭。

**推荐的生产配置示例**（本地 Ollama 承担内部/敏感，公开数据优先外部；仅示例值，凭据不写入 JSON）：

```bash
export METAWEAVE_AI_EMBEDDING_PROVIDER=router
export METAWEAVE_AI_EMBEDDING_DEFAULT_DATA_CLASS=internal
export METAWEAVE_EMBEDDING_EXTERNAL_API_KEY='由密钥管理注入，不回显'
export METAWEAVE_AI_EMBEDDING_ROUTES='[
  {
    "name": "ollama-local",
    "provider": "ollama",
    "baseUrl": "http://127.0.0.1:11434/v1",
    "model": "bge-m3",
    "dim": 1024,
    "timeout": "20s",
    "maxRetries": 1,
    "rpm": 300,
    "maxConcurrency": 2,
    "allowedDataClasses": ["public", "internal", "sensitive"],
    "priority": 10,
    "failureThreshold": 3,
    "cooldown": "30s",
    "enabled": true
  },
  {
    "name": "siliconflow-public",
    "provider": "openai",
    "baseUrl": "https://api.siliconflow.cn/v1",
    "apiKeyEnv": "METAWEAVE_EMBEDDING_EXTERNAL_API_KEY",
    "model": "BAAI/bge-m3",
    "dim": 1024,
    "timeout": "20s",
    "maxRetries": 2,
    "rpm": 600,
    "maxConcurrency": 4,
    "allowedDataClasses": ["public"],
    "priority": 50,
    "failureThreshold": 3,
    "cooldown": "30s",
    "enabled": true
  }
]'
```

上面没有设置 `embeddingSpace`，因此空间键默认等于各自的 `model`（`bge-m3@1024` 与 `BAAI/bge-m3@1024`）：`public` 优先外部项，外部的向量空间被钉住后，本地项因空间不同不参与公开回退；`internal`/`sensitive` 仍只允许本地项。**只有在目标 Ollama 与外部服务上实测同一文本的向量余弦/检索相关性并确认兼容后**，才可给两项设置相同的 `embeddingSpace`（例如 `"bge-m3-1024"`）以启用公开数据的跨地回退；不能仅凭模型同名宣布兼容。若无法确认兼容，保持默认空间不同即可，公开数据不会跨模型回退；也可以直接删掉外部项做纯本地部署。只做内部部署时无需配置任何外部项/外部 key。

**main.go 最小接线片段**（本次不修改 `cmd/metaweave/main.go`，由 lead 合入时替换原 `embedding.New(embedding.Config{...})` 块）：

```go
if cfg.AIEmbedding != nil {
    embedder, err := embedding.NewFromConfig(cfg.AIEmbedding, embedding.WithMetrics(registry))
    if err != nil {
        return fmt.Errorf("init embedding provider: %w", err)
    }
    knowledgeOpts := []appknowledge.Option{appknowledge.WithMetrics(registry)}
    // 可选：只有存在“资源级分级”的可信来源时才注入；否则保持默认分级
    // （通常是 internal，全部走本机，安全兼容）。
    if resolver != nil {
        knowledgeOpts = append(knowledgeOpts, appknowledge.WithDataClassResolver(resolver))
    }
    knowledgeService := appknowledge.NewService(postgresknowledge.NewRepository(database), embedder, permService, knowledgeOpts...)
    docService.SetKnowledgeIndexer(knowledgeService)
    knowledgeRetriever = knowledgeService
    slog.Info("ai knowledge retrieval enabled",
        "provider", cfg.AIEmbedding.Provider, "defaultDataClass", cfg.AIEmbedding.DefaultDataClass,
        "model", embedder.Model(), "dim", embedder.Dimension())
}
```

`NewFromConfig` 也可用 `NewFromEnv(os.LookupEnv, embedding.WithMetrics(registry))` 替代（若启动时不经过 `config.LoadEmbeddingFromEnv`）。`ConfigFromEnv(lookup)` 仅在配置了 `ROUTES/PROVIDERS` 时返回 `*RouterConfig`，否则返回 `(nil, nil)`；只解析路由、不构造旧提供方。需要手工构造路由时用 `embedding.NewRouter(cfg, opts...)`，并用 `embedding.RouterConfigFromConfig(config.LoadEmbeddingFromEnv...)` 或自行填 `ProviderConfig`。旧 `embedding.New(Config)` 调用无需任何改动；不配 embedding env 时 `cfg.AIEmbedding==nil` 路径也不变。

**重要接线边界**：仓库当前没有已持久化的“知识资源数据分级”字段或可信解析器。本次不改 `main.go`，默认 `embedding.NewFromConfig(cfg.AIEmbedding)` 之后知识服务只调用 `Embed`，即所有索引/查询使用 `DefaultDataClass`（默认 `internal`）；只有 lead 提供并注入 `WithDataClassResolver`（或业务代码直接调用 `EmbedClass`）时，`public` 才会走外部提供方。不得为了让公开数据外发而把全局默认分级改成 `public` 却把所有资源当公开；那会破坏分级隔离。在该解析器接入前，安全行为是全部走本地，外部提供方的公开路由能力可通过探针 CLI 与单测验证。

### 7. 选型与部署（默认方案）

- **内部/敏感默认**：本机 Ollama，模型建议 `bge-m3`（多语言中文效果稳定、支持长上下文，常见 1024 维；以实际 `ollama pull bge-m3` 输出的维度为准并在路由中固定 `dim`）。Ollama 的 `/v1/embeddings` 与 OpenAI 兼容：请求 `{model,input:[...]}`、响应 `data[{embedding,index}]`，已有兼容客户端直接复用，本次仅注册 `ollama` 提供方名称（BaseURL 需写到 `/v1`）。不引入新依赖。也可换成本机关联的 OpenAI 兼容推理服务（vLLM/TEI 等，需注册同名 `openai` provider + 正确 `baseUrl`）。
- **公开数据可选外部**：可接我方已评估的 OpenAI 兼容服务（如 SiliconFlow `BAAI/bge-m3`、阿里百炼 `text-embedding-v3` 等）；模型、维度、价格与额度必须以采购时的官方文档/合同为准，本决策不冻结任何外部供应商的 SLA 或价格。外部项只能出现在 `allowedDataClasses:["public"]` 的显式配置中；凭据通过 `apiKeyEnv` 指向密钥管理器/进程环境注入，不写进 JSON、文档、日志或镜像。
- **模型/维度冻结**：上线前在同一测试集比较候选模型的召回与延迟，冻结 `model`、`dim`、`embeddingSpace`；任何一项变化都视为向量空间迁移，不是零成本配置调整。

**Ollama 部署要点**（示例，不安装/改动本机环境）：

```bash
# 仅监听回环；不要把 11434 直接暴露到不可信网络
OLLAMA_HOST=127.0.0.1:11434 ollama serve
ollama pull bge-m3
curl -sS http://127.0.0.1:11434/v1/embeddings \
  -H 'Content-Type: application/json' \
  -d '{"model":"bge-m3","input":["打印机卡纸"]}' | python3 -c \
  'import json,sys; d=json.load(sys.stdin); print(len(d["data"][0]["embedding"]))'
```

输出维度必须等于路由 `dim`。`provider=ollama` 默认不带鉴权头（无需 apiKey）；Ollama 在回环上即可满足内部/敏感数据不出主机。容器/多实例部署时必须保证 `baseUrl` 真正指向本机回环或运维验证过的本机 socket/代理，否则非回环一律按外部提供方默认仅 `public` 处理。

**容量估算（规划假设，非本机实测基准）**：

- 每批最多 32 条、单条 64 KiB；知识切片默认 800 字符、重叠 120。假设平均每切片 500–800 个中文/混合 token，1 万个切片约 500–800 万 token 的一次全量索引。
- 文本仅替换/新增文档时重建该文档，不需要每写必全量；若提供方/模型切换则必须全量重建（见限制）。
- CPU 推理 `bge-m3`（约 5.7 亿参数）吞吐强烈依赖核心数、量化与输入长度；用保守规划值 100–300 token/s/进程，则单条 600-token 切片约需 2–6 秒，`maxConcurrency=2` 时约 0.3–1 条/秒，1 万切片约 3–9 小时。16 核以上现代 CPU 可从此起步；若 NVMe/GPU 可用，以 `ollama` 的实际 tokens/s 压测替换该假设。CPU 建议先 `maxConcurrency=2`、`rpm=300`，按 P95 延迟与队列等待调整。
- 显存/内存：`bge-m3` 权重按量化约数百 MB 到 1 GB 级，运行时另需上下文/批处理内存，建议为该进程预留 ≥4 GiB 并留出系统余量；并发与长输入会抬高内存。维度 1024 时每个切片向量约 4 KiB（`float32`），还需数据库 JSON/行开销，按 10 万切片至少约 0.4 GiB 原始向量额外估算；切片/索引的精确存储以 PostgreSQL 实测为准。
- 限流值应低于 Ollama/模型服务的安全并发吞吐（它本身会排队）；`timeout` 需大于正常单批 P99，否则重试会放大负载。外部服务按合同 QPS/RPM 与费用配额设置 `rpm`/`maxConcurrency`，避免用本地默认值直接套用。

## 后果与限制

1. **不兼容向量空间切换**：已有切片表中没有提供方/模型版本列，切换 `model`、`dim` 或同一分级的 `embeddingSpace` 后旧向量不会被自动重新嵌入，查询向量与新空间不可比较，必须全量重建知识切片（当前无管理端一键重建任务，只能通过重新保存文档/后续重建任务完成）。因此不要在没有重建计划时修改路由的模型、维度或空间；`embeddingSpace` 只能用于声明已实测兼容的空间。
2. **无自动供应商 SLA/采购失败切换**：不在进程内做主备外部 SaaS 的自动多云切换；外部候选只在显式配置、同分级且同向量空间时才有回退意义。外部限额、价格、可用性与 DPA 由运维/采购决定，本方案只保证失败时不会越权外发，并在所有候选失败时返回脱敏的 `RouterError`。
3. **默认 `Embed` 不带真实资源分级**：知识服务只有注入 `WithDataClassResolver` 才按资源分级；当前仓库无持久化资源分级来源，未接线时全部按默认分级（`internal`）处理。这是安全默认，但意味着公开数据不会自动利用外部提供方——需要 lead 完成可信分级来源与 resolver 接线。
4. **健康检查非主动巡检**：没有新增管理 HTTP 端点、无后台定时探测；`Snapshot()` 仅反映已有流量和熔断状态，探针 CLI 需要外部 cron/部署脚本主动执行。长期无流量时不会发现提供方已经不可用，直到下一次真实请求或主动探针。
5. **多实例状态不共享**：限流、并发信号量、熔断器都是单进程内存态；N 个 MetaWeave 副本会各自按 `rpm` 计，实际对外总请求可达 N×rpm，容量预估与外部配额需按副本数折算。重启清空熔断和计数。
6. **限流等待占用调用方**：限流不是快速失败；大文档在低 RPM 下会在 embed 调用内排队，增加文档写入延迟，受调用方 context 约束。`Retry-After` 未被用作退避时长；重试退避上限由 `RetryMaxDelay` 控制。
7. **没有自动嵌入蒸馏/重排/SLA 监控告警**：现有指标可接 `/metrics` 与运维告警规则，但本次未修改部署告警配置或运行手册；告警阈值与值班手册由运维后续补充。外部提供方只默认公开，但 `internal` 显式授予外部是允许的（由配置负责人承担审批）；`sensitive` 外发只能通过全局显式旗标 + HTTPS，且仍然强烈不建议。
8. **真实 Ollama/外部服务凭据未在本环境验收**：测试使用内置 `httptest` 假提供方走完整配置→工厂→HTTP 客户端链路；本机 Ollama 进程与生产凭据不属于本次可重复测试范围，上线前必须按第 7 节用真实模型执行探针与 RAG 检索回归。

## 未选择的替代方案

- **仅靠文档约定选择外部提供方**：无法防止敏感数据误发；被本决策的分级默认权限与硬校验替代。
- **单一外部 SaaS 承担所有分级**：不满足内部/敏感不出域与国产化离线部署要求；保留为纯公开数据或测试的显式选项。
- **不同模型间自动回退**：看似提高可用性，实际产生不可比较的向量并污染既有切片；被本决策“同向量空间才回退”替代，需显式声明空间并在上线前验证。
- **在 HTTP handler / 数据库增加管理 API 与迁移**：超出本切片的并行冲突边界（不改 `main.go`/`handler.go`/迁移/登记册）；用可注入的 `EmbedClass` + `RouterConfig` + 现有 `metrics.Registry` 与 Snapshot/CLI 满足默认方案，管理接口与全量重建留后续。

## 实施与验证

实现文件、测试命令与结果、迁移/接线边界、探针用法详见 [S9-013](../../09-实施/S9-013-DEF-047-Embedding分级路由与本地提供方.md)。核心证据：`go test` 覆盖旧配置兼容、路由配置非法启动、敏感隔离、优先/回退、超时/429 重试、限流等待、并发上限、熔断冷却与恢复、批次/输入限制、内置 httptest 端到端（含 `apiKeyEnv`）、知识服务分类透传及探针 CLI 脱敏；`go test -race` 与 `go vet` 通过。
