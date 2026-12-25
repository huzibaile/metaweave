# ADR-059：DMS 文档当前版本全文检索（应用层提取 + PostgreSQL tsvector/GIN）

- 状态：已接受
- 日期：2026-12-19
- 决策者：架构负责人、开发负责人、产品负责人
- 关联：[REQ-DMS-001](../../01-产品/文档多版本管理.md)、[ADR-052](ADR-052-项目文档多版本管理.md)、[S9-006](../../09-实施/S9-006-DMS全文检索.md)、DEF-051
- 关系：补齐 [ADR-052](ADR-052-项目文档多版本管理.md) 中 DMS 仅元数据检索的缺口，不改变版本/锁/定稿状态机与既有权限资源 `dms`。

## 背景

DEF-051（文档内容全文检索）此前因「正文提取、索引构建、按权限过滤的检索链路」暂缓，v1 仅支持空间树浏览与元数据过滤。文档规模增长、实施与验收场景需要按正文找文档（例如定位“验收标准”写在哪份测试报告里），且必须满足登记册的关闭判据：提取/索引/权限过滤方案明确、检索结果不泄露无权文档、有一致性与权限验证。

## 决策

1. **存储与服务端引擎**：在既有 PostgreSQL 内新增 `dms_search_index`（迁移 `000034_dms_search_index.sql`），每份文档仅保留**当前版本**一条：`document_id` 主键（外键 `dms_document` 级联删除）、`version_no`、`sha256`、`index_status`（`ok`/`empty`/`unsupported`/`failed`）、`content_text`、`search_vector tsvector`（GIN 索引 `dms_search_index_vector_gin`）、`indexed_at`。不引入外部搜索引擎、不同步双写中间件，沿用现有 PostgreSQL 备份/迁移/事务边界。
2. **应用层提取与切词**：版本写入事务内由 Go 应用层读取对象存储 blob、提取纯文本并切词，再 `UpsertSearchIndex` 与版本写入同事务提交——上传新版本、回滚到历史版本、模板初始化生成 v1 三条路径都刷新索引；任何提取失败只记录索引状态，不阻断版本写入。支持标记为可提取的纯文本/Markdown/HTML/Office Open XML（docx/xlsx/pptx）/ODF/PDF 等格式；单文件提取上限 20 MB（超过标 `unsupported`）、正文截断 200,000 字符；不做 OCR、不做加密文档解密、不解析二进制载荷。
3. **词元与查询**：`internal/domain/dms/searchtext.go` 的纯函数 `TokenizeSearchText` 把连续拉丁/数字转小写整体作为词元（查询支持前缀匹配），连续汉字切相邻二元组、孤立单字保留；标点空白为分隔符。查询 `q` 去首尾空白后 1–200 字符，`limit` 正整数，默认 20、上限 50（超过按 50 截断）。先用 `to_tsquery('simple', …)` 做倒排匹配，再按标题先于正文、`ts_rank_cd` 降序、`updated_at` 降序排序；倒排无命中时退回一次标题/正文子串匹配，覆盖单个汉字、被标点切开的词元等边角写法。响应只回命中位置 `matchedIn`（`title`/`content`/`both`）与窗口摘要 `snippet`（标题命中不返回正文片段），不回传整段正文。
4. **只能命中当前版本**：倒排/子串查询都 `JOIN dms_search_index i ON i.document_id = d.id AND i.version_no = d.current_version_no`，且写入时以版本号覆盖；旧版本即使残留历史词元也不会命中。标题实时取 `dms_document.title`，文档改名后无需重建即可按新标题命中；正文命中必然对应当前版本索引。`indexStatus` 随命中返回，前端可解释「不支持提取正文 / 空文本 / 正文提取失败」。
5. **权限与审计**：新增服务路由 `GET /api/v1/dms/search?q=&limit=`，服务层**先**判定 `dms.read`（`authorize` 默认拒绝，含兼容授权路径），无权限直接 403 且不触发任何仓储查询；不做跨空间匿名检索、不做缓存旁路。`POST /api/v1/dms/search/reindex` 仅 `dms.admin` 可调用，全量重建当前版本索引并写审计 `dms.search.reindex`（资源 `dms_search`，含 total/indexed/empty/unsupported/failed/skipped 计数）；检索本身为读操作不写审计。管理前端「重建索引」按钮仅对具备 `admin` 能力的入口显示，需用户确认后调用。
6. **失败与演进边界**：提取/切词在事务外计算、事务内落库；`ReindexSearch` 逐文档执行，读取/存储错误返回错误，单个文件提取失败计入 `failed` 不阻断其余文档。索引为可重建派生数据，不新建事件/Outbox 链路；未来接入独立检索引擎（如 AI RAG）时以本表与 `/dms/search` 为契约基线，不改变版本模型。

## 被否决的备选

- **引入 Elasticsearch/OpenSearch 等外部引擎**：运维与部署成本高，离线交付与备份一致性复杂；v1 数据规模用 PostgreSQL tsvector/GIN 足够。
- **只在查询时临时遍历 blob 子串匹配**：无法接受大文档/多版本的全表 IO，且版本一致性与排序性能差。
- **为每个历史版本都建检索索引**：需求是找「当前文档」；历史版本会带来权限/时效误命中与存储放大，只保留当前版本并随版本号覆盖更简单。
- **把正文检索做成 AI RAG 专用接口或直接暴露全文**：会绕过文档权限并扩大数据面；本 ADR 只做权限内的命中/摘要检索，RAG 切片另文。
- **前台在浏览器本地搜索已加载列表**：只覆盖当前页数据，无法满足全库检索与权限边界。

## 影响与未纳入

- 后端：`migrations/000034_dms_search_index.sql`；`internal/domain/dms`（索引/命中模型、`TokenizeSearchText`、`BuildSearchQuery`）；`internal/app/dms/content.go`（正文提取与状态）、`search.go`（`SearchDocuments`/`ReindexSearch`/摘要）；`internal/app/dms/service.go` 三处版本写入事务内更新索引；`internal/adapter/postgres/dms/repository.go`（`UpsertSearchIndex`/`SearchDocuments`/重建辅助查询）；`internal/adapter/httpapi/v1/dms_handler.go` 两条路由；`cmd/metaweave/main.go` 依赖装配。
- 前端：`web/src/views/DmsView.vue` 顶部「全文检索」卡片（输入/搜索/清除/重建索引、命中标签、摘要、空结果、点击查看跳文档详情）；`web/src/api/api.ts`、`types.ts` 新增类型与方法；`web/src/api/dmsSearch.test.ts`。
- 未纳入：OCR/图片文字识别、加密文档解密、Office 在线预览（DEF-050）、多归属文档（DEF-052）、历史版本全文命中、拼写纠错/同义词/高亮分词、外部检索引擎与 AI RAG 复用（S6-011 另行接入）、搜索词审计。
- 文档：新增本 ADR、`docs/09-实施/S9-006-DMS全文检索.md`；关闭暂缓工作登记册 DEF-051；更新需求追踪矩阵 WEB-004 证据。

## 验证

- Go 单测：`internal/domain/dms/searchtext_test.go`（切词/查询构造）、`internal/app/dms/content_test.go`（各格式提取、二进制/超大/失败状态）、`internal/app/dms/search_test.go`（索引随当前版本迁移/旧版本失效、模板初始化正文入库、索引状态、权限/重建审计、默认值与上限）、`internal/app/dms/service_test.go`。
- Go 集成测试：`internal/adapter/postgres/integration/dms_search_integration_test.go`（`TestDMSSearchTruthFollowsCurrentVersionOnPostgres`、`TestDMSSearchConcurrentReadersSeeConsistentVersionIndex`：真实 PostgreSQL 上的迁移、正文倒排与标题检索、旧版本失效、并发读写一致）。
- 前端：`web/src/api/dmsSearch.test.ts` 4 条；`make web-check`（type-check/lint/113 单测/构建 embed）。
- 真实后端 E2E：`web/e2e-real/search.real.spec.ts` 5 条 + 全量 18 passed（2026-12-19，真实 Go 服务 + PostgreSQL + JWT/权限强制，见 S9-006）。浏览器矩阵回归沿用既有配置。
