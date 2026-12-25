# S9-013 DEF-047：Embedding 分级路由与本地提供方实施记录

- 文档编号：S9-013
- 版本：v1.0
- 状态：已实现并通过自动化验证（可运行默认方案）
- 完成日期：2026-12-20
- 关联：[ADR-067](../02-架构/决策记录/ADR-067-Embedding分级路由与本地提供方.md)、[S6-011 知识检索 RAG](S6-011-AI知识检索RAG.md)、[AI 向量化与国产化部署](../05-运维/AI向量化与国产化部署.md)、[DEF-047 登记项](../00-治理/暂缓工作登记册.md)

## 结论

DEF-047 的可运行默认方案已落地：保留旧单提供方 `embedding.New(Config)` 行为，新增按显式数据分级路由的 `embedding.NewRouter` / `embedding.NewFromConfig` / `embedding.NewFromEnv`；默认本机（loopback）Ollama `/v1/embeddings` 承接 `internal`/`sensitive`，外部 OpenAI 兼容提供方默认只接收 `public`；具备每提供方超时、重试、RPM 限流、并发上限、熔断/半开恢复、向量数量/索引/维度校验、指标和脱敏错误；提供可选健康探针 CLI。测试使用内置 `httptest` 假提供方完成真实 HTTP/配置/客户端的端到端验证，并另用本机假 HTTP 服务实际运行了探针二进制。

本次未改 `cmd/metaweave/main.go`、`internal/adapter/httpapi/v1/handler.go`、web、Makefile、登记册/矩阵、迁移或已有 RAG 排序/权限语义；未提交 git。

## 文件清单

### 修改（仅必要的最小改动）

| 文件 | 修改内容 |
| --- | --- |
| `internal/adapter/ai/embedding/client.go` | 导出脱敏可分类的 `HTTPError`（保留原错误文案）；新增 `ErrResponseDecode`、`ErrVectorCountMismatch`、`ErrVectorIndexOutOfRange`、`ErrDimensionMismatch`、`ErrVectorMissing` 等 sentinel，旧公开 API/行为保持兼容，供路由层判断校验失败 |
| `internal/platform/config/config.go` | `AIEmbeddingConfig` 追加 `Routes`、`DefaultDataClass`、`AllowExternalSensitive`；`loadEmbedding` 先加载路由配置，否则沿用原单提供方加载逻辑 |
| `internal/app/knowledge/service.go` | `Service` 增加可选资源级分级解析器字段/选项；`IndexDocument`、`Retrieve` 在配置了解析器且 embedder 支持时使用 `EmbedClass`，否则继续原 `Embed` 路径。切片、余弦相似度、权限过滤和检索结果语义不变 |

### 新增

| 文件 | 作用 |
| --- | --- |
| `internal/adapter/ai/embedding/router.go` | 分级路由核心、候选选择、同向量空间钉选与回退、熔断状态、校验、汇总错误、Snapshot、指标注册 |
| `internal/adapter/ai/embedding/ratelimit.go` | 每提供方滑动窗口 RPM 限流器与等待 |
| `internal/adapter/ai/embedding/env.go` | `RouterConfigFromConfig`/`ConfigFromEnv`/`NewFromConfig`/`NewFromEnv`，路由环境变量解析与默认兼容 |
| `internal/adapter/ai/embedding/ollama.go` | 注册 `ollama` 提供方名，复用 OpenAI 兼容 `Client`（`/v1/embeddings`，无新依赖） |
| `internal/adapter/ai/embedding/router_test.go` | 路由校验、分级隔离、优先级/回退/脱敏、超时、维度/数量校验、指标、空输入等 |
| `internal/adapter/ai/embedding/router_resilience_test.go` | 429 重试退避、限流等待与 context、并发上限、熔断冷却/恢复、半开单探测、批次与输入上限 |
| `internal/adapter/ai/embedding/router_env_test.go` | 新路由 env 端到端（含 `apiKeyEnv`）、旧单提供方 env 兼容、router 缺 routes/未知提供方等启动错误、`NewFromEnv` 透传 metrics |
| `internal/platform/config/embedding_config.go` | 路由 env 环境变量解析、范围校验、默认分级、内部/外部敏感硬闸门；`LoadEmbeddingFromEnv` |
| `internal/platform/config/embedding_config_test.go` | 新路由解析/别名/默认值/非法配置/去重/`apiKeyEnv` 测试；旧 env 兼容测试 |
| `internal/app/knowledge/routing.go` | 可选 `ClassifiedEmbedder` 接口与 `WithDataClassResolver` 选项 |
| `internal/app/knowledge/routing_test.go` | 索引与查询按资源分级路由、空分级回退旧路径、旧 embedder 兼容、未知分级拒绝不降级 |
| `cmd/metaweave-embedding-probe/main.go` | 健康探针 CLI：读 env，按分级调用 `EmbedClass`，输出单行 JSON；无配置/失败非零退出，错误脱敏 |
| `cmd/metaweave-embedding-probe/main_test.go` | 探针成功、分级拒绝、供应商错误脱敏、旧模式标注、无 provider、flag/超时与分级优先级测试 |
| `docs/02-架构/决策记录/ADR-067-Embedding分级路由与本地提供方.md` | 决策、路由语义、默认权限、可靠性与运维/容量/限制 |
| `docs/09-实施/S9-013-DEF-047-Embedding分级路由与本地提供方.md` | 本文：实际实现、测试证据、接线与运维说明 |

## 实际实现要点

### 公开 API

```go
// 旧调用完全不变
embedder, err := embedding.New(embedding.Config{Provider: "openai", BaseURL: ..., Model: ..., Dim: ...})

// 新路由直构
router, err := embedding.NewRouter(embedding.RouterConfig{Providers: []embedding.ProviderConfig{...}},
    embedding.WithMetrics(registry))
vectors, err := router.EmbedClass(ctx, texts, embedding.DataClassSensitive)

// 生产接线（main.go 用）
embedder, err := embedding.NewFromConfig(cfg.AIEmbedding, embedding.WithMetrics(registry))
// 或
embedder, err := embedding.NewFromEnv(os.LookupEnv, embedding.WithMetrics(registry))
// 路由专用：embedding.ConfigFromEnv(os.LookupEnv) 返回 (*embedding.RouterConfig, error)，仅路由 env 存在时非 nil
```

- `Router` 实现旧 `Embed(ctx, texts)`（使用默认分级）及可选扩展 `ClassifiedEmbedder.EmbedClass(ctx, texts, dataClass)`。`dataClass` 仅接受 `public`/`internal`/`sensitive`；未知分级在发出 HTTP 前即被拒绝（`ErrInvalidDataClass`）。
- `knowledge.WithDataClassResolver(func(ctx context.Context, resourceID string) string)` 是知识服务的可选分级入口；未提供时走旧 `Embed`。分级器返回未知分级不会回退旧路径。
- `NewFromConfig(nil)` 返回 `(nil, nil)`，保留 `main` 中“未配置 embedding 即关闭知识检索”的判断。
- `embedding.New(Config)`、工厂 `Register`/`Factory`、旧 provider 配置 env 默认值保持原样。

### 默认安全规则（启动时校验）

- 本机仅指 loopback 主机名/IP：`localhost`、`*.localhost`、`127.0.0.0/8`、IPv6 `::1`（不做 DNS 解析；内网私有 IP 按外部处理）。
- 未配置 `allowedDataClasses`：本机默认 `public/internal/sensitive` 全部允许；非本机默认仅 `public`。
- 非本机在显式 `allowedDataClasses` 中包含 `sensitive` 时，必须同时设置 `allowExternalSensitive=true`（env `METAWEAVE_AI_EMBEDDING_ALLOW_EXTERNAL_SENSITIVE=true`）且 `baseUrl` 为 `https`，否则启动失败；不满足时绝不会向该提供方发送敏感数据。
- 路由默认分级：`METAWEAVE_AI_EMBEDDING_DEFAULT_DATA_CLASS` 优先，兼容 `METAWEAVE_DATA_CLASSIFICATION`，否则 `internal`。默认分级启动时必须至少有一个启用的合规候选，否则启动错误。
- 只回退到**同分级且同向量空间**（`embeddingSpace + "@" + dim`，空间默认等于 model）的其他合规候选。优先候选定义了该分级的向量空间；不同空间的提供方被忽略并计入 `IgnoredDifferentSpace`，防止混合不可比较向量。无候选返回 `ErrNoEligibleProvider`；全部候选失败返回脱敏的 `RouterError`（只包含分级、提供方名、错误类别/状态码、尝试次数，不包含正文或 API key）。

### 可靠性与限制

默认值（可通过 `RouterConfig` 或 env 调整）：单提供方 `timeout=20s`；`maxRetries=1`；`rpm=600`；`maxConcurrency=4`；`failureThreshold=3`；`cooldown=30s`；`RetryBaseDelay=100ms`、`RetryMaxDelay=1s`；单批最多 32 条、单条 64 KiB、单批合计 1 MiB。

- 每次 HTTP 尝试独立 `context.WithTimeout`；限流等待/信号量等待只受调用方 context 约束。每次重试前重新申请限流令牌和并发许可。
- 仅对 `429`、`5xx`、网络错误、提供方超时重试（指数退避）；其余 `4xx`、维度/条数/索引/解码错误不重试，直接回退。调用方取消/截止后立即返回且不计提供方失败。`Retry-After` 仅解析，未用来决定等待时长。
- 每提供方独立滑动窗口 RPM；额满时等待最早请求过期，等待可被取消且不消耗额度。每提供方独立信号量限制在途 HTTP（含重试）。
- 连续最终失败达到阈值后熔断打开，`cooldown` 内跳过；到期只允许一个半开探测，成功清零并恢复，失败重新打开。半开探测被取消会释放探测名额。
- 超批次输入按原顺序切分；超单条/超总量返回 `ErrInputTooLarge`（仅含索引/字节数，不含文本）；空输入不访问提供方。响应校验数量、索引范围/重复、向量非空且维度等于配置。
- 指标（可选 `WithMetrics(registry)`，也可读 `Router.Snapshot()`）：
  - `metaweave_ai_embedding_requests_total{data_class,result}`；
  - `metaweave_ai_embedding_attempts_total{provider,model,data_class,result}`；
  - `metaweave_ai_embedding_attempt_duration_seconds{provider}`；
  - `metaweave_ai_embedding_fallbacks_total{data_class}`；
  - `metaweave_ai_embedding_circuit_open{provider}`；
  - `metaweave_ai_embedding_circuit_skips_total{provider}`。
- 无新增 HTTP 管理端点；运行态通过 `Snapshot()`（`CircuitOpen`、`ConsecutiveFailures`、`CooldownUntil`、各计数）和独立探针 CLI 观测。限流/并发/熔断均为进程内状态，多副本各自独立，重启清空。

## 配置说明与接线

### env 示例（详细字段/边界见 ADR-067）

```bash
export METAWEAVE_AI_EMBEDDING_PROVIDER=router
export METAWEAVE_AI_EMBEDDING_DEFAULT_DATA_CLASS=internal
export METAWEAVE_EMBEDDING_EXTERNAL_API_KEY='由密钥管理注入，不写进代码或日志'
export METAWEAVE_AI_EMBEDDING_ROUTES='[
  {"name":"ollama-local","provider":"ollama","baseUrl":"http://127.0.0.1:11434/v1","model":"bge-m3","dim":1024,"timeout":"20s","maxRetries":1,"rpm":300,"maxConcurrency":2,"allowedDataClasses":["public","internal","sensitive"],"priority":10,"enabled":true},
  {"name":"external-public","provider":"openai","baseUrl":"https://api.siliconflow.cn/v1","apiKeyEnv":"METAWEAVE_EMBEDDING_EXTERNAL_API_KEY","model":"BAAI/bge-m3","dim":1024,"timeout":"20s","maxRetries":2,"rpm":600,"maxConcurrency":4,"allowedDataClasses":["public"],"priority":50,"enabled":true}
]'
```

注意：上面的两项没有设置 `embeddingSpace`，空间键默认等于各自的 `model`（`bge-m3@1024` 与 `BAAI/bge-m3@1024`），因此 `public` 优先走外部项后，本地项因空间不同不参与公开回退；**不同平台同名模型的向量不保证可比较**。若已实测兼容，才可给两项都设置同一个 `"embeddingSpace":"bge-m3-1024"` 以允许公开数据回退；否则保持默认或删掉外部项，不要把未验证的跨模型回退当作默认。`dim` 始终参与空间键。内部/敏感数据无论公开路由如何都不会发给 `external-public`。

纯本地最小配置（推荐作为没有资源分级来源时的默认部署）：

```bash
export METAWEAVE_AI_EMBEDDING_ROUTES='[
  {"name":"ollama-local","provider":"ollama","baseUrl":"http://127.0.0.1:11434/v1","model":"bge-m3","dim":1024,"enabled":true}
]'
```

不配 `PROVIDER=router` 也可，只要设置了 `ROUTES`/`PROVIDERS`（二者同时设置且值不同报错）；同时存在 `PROVIDER` 时必须为 `router`。路由和旧单提供方 env 变量不允许混用。旧部署保持原 env 即可，无需设置任何新变量。

### `cmd/metaweave/main.go` 最少接线片段

本次按约定未修改 `main.go`。lead 接线时可把现有 `embedding.New(embedding.Config{...})` 初始化块替换为：

```go
if cfg.AIEmbedding != nil {
    embedder, err := embedding.NewFromConfig(cfg.AIEmbedding, embedding.WithMetrics(registry))
    if err != nil {
        return fmt.Errorf("init embedding provider: %w", err)
    }
    knowledgeOpts := []appknowledge.Option{appknowledge.WithMetrics(registry)}
    if resolver != nil { // 可选：仓库当前无持久化资源分级来源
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

具体变量名/函数签名以 lead 当时 `main.go` 为准；关键是 `embedding.NewFromConfig(cfg.AIEmbedding, embedding.WithMetrics(registry))`（或在入口用 `embedding.NewFromEnv(os.LookupEnv, embedding.WithMetrics(registry))`）。若不注入 `resolver`，所有知识 indexing/retrieve 都走默认分级（默认 `internal`），安全但不会使用外部公开路由。切勿为了使用外部而把全局默认分级改成 `public`。`WithMetrics` 对旧单提供方是 no-op，传入不会破坏兼容。

## 测试命令与实际结果

环境：macOS，Go 仓库 `/Users/daluo/data/code/metaweave`；运行命令前设置构建缓存到 `/tmp/metaweave-embedding-gocache`（沙箱不允许写默认 Go 模块缓存外的部分目录；不影响代码行为、不使用新第三方依赖）。验证时间：2026-12-20。

```bash
export GOCACHE=/tmp/metaweave-embedding-gocache
go test -count=1 ./internal/platform/config ./internal/app/knowledge \
  ./internal/adapter/ai/embedding ./cmd/metaweave-embedding-probe
# ok  internal/platform/config        0.503s
# ok  internal/app/knowledge          0.963s
# ok  internal/adapter/ai/embedding   1.692s
# ok  cmd/metaweave-embedding-probe   1.080s

go test -race -count=1 ./internal/adapter/ai/embedding
# ok  internal/adapter/ai/embedding   1.937s

go vet ./internal/platform/config ./internal/app/knowledge \
  ./internal/adapter/ai/embedding ./cmd/metaweave-embedding-probe
# 无输出（通过）

gofmt -l internal/adapter/ai/embedding internal/platform/config/embedding_config.go \
  internal/platform/config/embedding_config_test.go internal/app/knowledge/routing.go \
  internal/app/knowledge/routing_test.go cmd/metaweave-embedding-probe
# 无输出（全部已格式化）

go build -o /tmp/metaweave-embedding-probe ./cmd/metaweave-embedding-probe
# 成功
```

测试覆盖（均为真实 `httptest.NewServer` 回环 HTTP，不是 mock 方法）：

- 路由配置：非法字段/范围/URL、重复名、未知 provider、`apiKey`/`apiKeyEnv` 互斥、`apiKeyEnv` 未设置、非本机敏感硬闸门、默认 class 无候选、空默认 class 回落 `internal`；旧单提供方 env 与旧 `New` 工厂测试全部保留通过。
- 路由语义：敏感只走允许本地的提供方；`public` 可按优先级走外部；失败回退不越过分级边界；默认分级按 `internal`；未知 class 拒绝；全部失败错误不含输入文本/密钥/响应正文。
- 回退场景：超时（慢提供方触发 per-attempt timeout 后回退）、`429`（短 `RetryBaseDelay`/`RetryMaxDelay` 验证退避与重试后成功/回退）、`5xx`/网络错误、维度不一致、响应数量不一致（均不把坏向量交给上层）。
- 可靠性：滑动窗口限流等待及 context 取消、maxConcurrency 在途请求上限、熔断连续失败打开→冷却跳过→半开单探测→成功恢复、半开失败重新打开、批次切分/顺序/输入大小错误、指标与 Snapshot 计数。
- 配置→工厂→客户端端到端：env `ROUTES` + `apiKeyEnv` 创建 Router，真实 HTTP 到 `httptest` `/v1/embeddings`，检查 Authorization、模型、返回向量；旧单提供方 env 也走真实 HTTP；`NewFromEnv` 透传 `WithMetrics` 后可读注册表文本中的计数。
- 知识服务：`IndexDocument`/`Retrieve` 分别按同一资源分级调用 `EmbedClass`；空解析结果/无解析器/旧 embedder 保持旧 `Embed`；未知分级不会回退旧路径。
- 探针 CLI：无 provider 退出 1 并说明配置方法；路由敏感成功；非法 class 不访问提供方；提供方 500/502 响应正文和输入、key 不泄露；旧单提供方模式标注 `routed:false` 且不回显密钥；flag/超时错误退出 2；class 优先级正确。

探针二进制额外实跑（本机临时 Python 假 HTTP 服务 `127.0.0.1:38147`，验证 `apiKeyEnv` Bearer 头与真实进程/环境变量链路）：

```bash
ROUTES='[{"name":"local-fake","provider":"ollama","baseUrl":"http://127.0.0.1:38147/v1","model":"fake-bge-m3","dim":64,"apiKeyEnv":"FAKE_LOCAL_EMBEDDING_KEY","timeout":"5s","maxRetries":0,"enabled":true}]'
OUT=$(METAWEAVE_AI_EMBEDDING_PROVIDER=router METAWEAVE_AI_EMBEDDING_ROUTES="$ROUTES" \
  FAKE_LOCAL_EMBEDDING_KEY=local-probe-secret \
  /tmp/metaweave-embedding-probe -data-class sensitive -text 'local probe only')
echo "exit=$?"   # exit=0
echo "$OUT"
# {"status":"ok","routed":true,"dataClass":"sensitive","model":"fake-bge-m3","dimension":64,"inputs":1,"vectors":1,"latencyMs":1.982}
# 输出中无 local-probe-secret 与 'local probe only'
```

探针无 provider 实跑输出（退出码 1）：

```json
{"status":"error","routed":false,"dataClass":"internal","inputs":0,"vectors":0,"latencyMs":0,"error":"no embedding provider configured: set METAWEAVE_AI_EMBEDDING_ROUTES (multi-provider routing) or METAWEAVE_AI_EMBEDDING_PROVIDER/BASE_URL/MODEL/DIM (legacy single provider)"}
```

**未在本环境执行的验证**：没有真实 Ollama 进程、真实外部供应商账号/凭据或生产网络出口，因此未跑生产 embedding 模型、真实计费/延迟/配额与检索相关性对比。内置假提供方验证的是协议、配置、路由与客户端行为，不代表真实模型吞吐。`go build ./cmd/metaweave` 在本沙箱尝试下载并行工作新增依赖时被默认模块缓存权限阻止（`operation not permitted`），不是本次包编译错误；`embedding`、`config`、`knowledge`、探针均独立通过测试/vet/build。未修改依赖清单。

## 运维手册

1. **部署 Ollama（本机/单机默认）**：仅绑定 `127.0.0.1:11434`，按需 `ollama pull bge-m3`（或经验证的本地 OpenAI 兼容模型），用 `curl http://127.0.0.1:11434/v1/embeddings` 确认返回数组维度，写下该值作为路由 `dim`。确保路由 `baseUrl` 以 `/v1` 结尾且确实为 loopback。
2. **开机/上线探针**：设置与主服务相同的 env 后执行 `metaweave-embedding-probe -data-class internal`（公开外部链路单独用 `-data-class public`），检查退出码为 0 且 JSON `status=ok`、`dimension==配置值`；将它挂到部署后脚本/定时任务（例如每分钟）即可作为主动健康检查。不要把真实敏感文本放命令行参数/历史，默认探针文本是无业务含义的固定短句；失败时只输出脱敏错误。无 provider 配置时退出 1。
3. **日常观测**：在既有 metrics endpoint 查看 embedding 请求/尝试/延迟/回退/熔断指标；按 `provider` 维度做面板。`metaweave_ai_embedding_circuit_open` 为 1 表示冷却中；若回退持续增长或失败率高，先看提供方状态/超时/限流设置；不要靠调大 `maxRetries` 掩盖持续过载。
4. **变更模型/维度**：禁止直接改 `model`/`dim`/`embeddingSpace` 后重启了事。先确认所有知识需要全量重建（当前无自动全量重建任务/迁移），按 [ADR-067 限制](../02-架构/决策记录/ADR-067-Embedding分级路由与本地提供方.md) 处理；新旧向量不可混用。仅修改非空间参数（timeout、rpm、优先级、allowedDataClasses 等）可滚动发布。
5. **凭据**：外部 key 用 `apiKeyEnv` 指向部署 secret/环境注入；不要写进 `ROUTES` JSON、文档、截图、告警或日志。启动错误会包含字段/环境变量名但不含 key 值。轮换 key 后重启对应实例并重跑探针。
6. **降级/应急**：全部候选失败时知识索引/检索的 embedding 调用返回脱敏错误，由上层按原有错误路径处理；当前无自动全量拒绝外部的静态开关外，最安全应急是配纯本地路由并重启，禁止临时把 `internal`/`sensitive` 授予不可信外部项或打开 `allowExternalSensitive`。多副本需按副本数折算外部/本机 RPM 与并发上限。

### 容量与选型建议（规划值，需现场基准修正）

- 选型默认：本地 Ollama `bge-m3`（多语言、长上下文、1024 维；以 `ollama show`/实际响应为准）；若需更强/更轻模型，以自有 RAG 测试集的召回、P95 延迟、CPU/GPU 内存为决策依据并冻结 model/dim/space。
- 知识切片默认 800 字符、重叠 120；假设每片 500–800 token，1 万切片约 500–800 万 token 一次全量重建。CPU 上 `bge-m3` 吞吐约 100–300 token/s/进程（保守规划值），并发 2 时约 0.3–1 片/秒，1 万片约 3–9 小时；GPU 或更高核心数应以实测替代。单个 Ollama 进程内存/显存建议预留 ≥4 GiB 并留系统余量；1024 维 float32 每片约 4 KiB 原始向量，另有索引/JSON 开销。`maxConcurrency=2`、`rpm=300` 可作为 CPU 起点按 P95 与队列调整，`timeout` 应大于正常批次 P99。
- 外部提供方默认只接 `public`，不得承接内部/敏感（即使显式配置允许 `internal`，也需配置负责人审批和合同约束；`sensitive` 外发需 `allowExternalSensitive=true` + https，不建议）。外部价格/额度/SLA 以采购时官方合同为准；本方案不做自动多供应商采购/SLA 保障。若声明跨地同空间回退，上线前必须实测同文本向量兼容性，否则不要设置相同 `embeddingSpace`。

## 未完成风险与后续

1. **资源级分级来源未接入**：本次只加 `WithDataClassResolver` 可选钩子，仓库无持久化资源分级字段/可信来源；未注入 resolver 时全部按默认 `internal`（安全、但外部公开路由默认不会生效，需要 lead 完成分级来源与接线决策）。不要在来源不可信时把全局默认设成 `public`。
2. **无自动向量重建**：模型/维度/空间变更需全量重建（仓库当前无自动重建任务）；切片表不存提供方/模型版本元数据，无法自动检测混用。
3. **真实提供方未验收**：无真实 Ollama/外部凭据/生产网络测试；上线前必须跑真实模型探针 + RAG 检索回归 + 容量压测，并按实际模型核对 `dim`。
4. **多副本与进程内状态**：RPM/并发/熔断按副本各自计算，无跨实例共享/全局配额；重启清空。无管理 HTTP 健康端点或后台主动巡检，依赖外部定时探针/已有 metrics 接入告警。
5. **业务未接 `EmbedClass` 的代码路径**：`knowledge.Service` 只有注入 resolver 才用分级；其他直接调用 `embedding.Embed` 的调用方默认走 `DefaultDataClass`。当前 `main.go` 按约定未改动，需 lead 按上面最小片段合入并执行真正构建/集成测试。
6. **文档/治理尚未同步**：本次按约束不修改旧运维文档、登记册/矩阵；DEF-047 状态与通过矩阵项由 lead/治理维护者另行更新。旧 `docs/05-运维/AI向量化与国产化部署.md` 仍描述单提供方 env，阅读时以 ADR-067/S9-013 为路由增量。

## 交付给 lead 的互操作摘要

- 改动/新增文件，测试命令与结果见上；未动 `main.go`/`handler.go`/web/Makefile/登记册/矩阵/迁移，无 git commit。
- 最少接线：把 `main.go` 的 embedding 初始化替换为 `embedding.NewFromConfig(cfg.AIEmbedding, embedding.WithMetrics(registry))`，错误返回带上下文；知识服务构造加可选 `appknowledge.WithMetrics(registry)`，只有存在可信资源分级来源时才加 `appknowledge.WithDataClassResolver(resolver)`；若想按公开数据自动外发，必须提供可信分级来源且不得用默认 `public` 冒充。旧的 `embedding.New(Config)` 调用可原样保留。
- env：`METAWEAVE_AI_EMBEDDING_PROVIDER=router`（或省略，只要设置 `ROUTES`）+ `METAWEAVE_AI_EMBEDDING_ROUTES` JSON 数组；`METAWEAVE_AI_EMBEDDING_DEFAULT_DATA_CLASS=internal`（或兼容 `METAWEAVE_DATA_CLASSIFICATION`）；key 用每项 `apiKeyEnv`；默认本地 Ollama `http://127.0.0.1:11434/v1`、`model=bge-m3`、实测 `dim`。完整字段、示例、容量/运维/限制/ADR 理由见 ADR-067 与本文。
