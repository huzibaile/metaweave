# S9-011 DEF-050 Office 只读预览实施记录（后端切片）

> 文档编号：S9-011　版本：v1.0.0　状态：后端只读预览切片已完成；真实 LibreOffice 转换待部署环境验证　完成日期：2026-12-20
> 关联需求：[DEF-050](../00-治理/暂缓工作登记册.md)（仅只读预览后端切片；在线编辑不在本次范围）　关联 ADR：[ADR-065](../02-架构/决策记录/ADR-065-Office只读预览与内网转换.md)

## 1. 目标与范围

交付 DEF-050 的只读在线预览后端：对当前文档版本提供 PDF 内联流与预览元数据，格式支持 Office 转换及原生 PDF；文档编辑继续走既有检出—本地编辑—检入状态机，不改锁、定稿、版本、索引或审计语义。Blob 留在内网，通过可插拔的内网 LibreOffice headless（`soffice`）转换，命令路径由配置/Option 注入，不把用户可控内容拼成 shell 命令。

不在范围：在线编辑/协同、前端查看器、下载接口改造、历史版本预览、密码文档解密、转换器集群/队列、数据库预览表。未改 `web`、`main.go`、`handler.go`、`dms_handler.go`、`internal/app/dms/service.go` 或迁移。暂缓登记册中 DEF-050 同时包含在线编辑，未在本切片中将整项标记关闭。

## 2. 落地内容

### 新增/修改文件

| 文件 | 内容 |
|---|---|
| `internal/app/dms/preview.go` | 新增 `PreviewConverter`、`CommandConverter`、`PreviewService`、`PreviewInfo`、稳定错误与 Option；`(*PreviewService)` 与 `(*Service)` 的 `Preview`/`OpenPreview` 方法；格式识别、Blob 私有副本、sha256 校验、转换、无界输出拒绝、缓存单飞与信号量；`EnablePreview` 注册显式配置。未新增 `internal/domain/dms/preview.go`，也未修改现有领域模型。 |
| `internal/app/dms/preview_test.go` | 新文件，package `dms_test`；假转换器、fake repo/audit spy 与真实 `CommandConverter` 假脚本测试。 |
| `internal/adapter/httpapi/v1/dms_preview_handler.go` | 新文件；`DMSPreviewService` 接口、`(*Handler).registerDMSPreviewRoutes(svc)`、元数据 JSON 处理器、PDF 内联流处理器与错误映射。未在 `Handler` 增加字段。 |
| `internal/adapter/httpapi/v1/dms_preview_handler_test.go` | 新文件；`httptest` 覆盖认证、鉴权参数透传、响应头/文件名净化、不支持格式、错误映射、流关闭、只读路由。 |
| `docs/02-架构/决策记录/ADR-065-Office只读预览与内网转换.md` | 选型、安全边界、限制与替代方案。 |
| `docs/09-实施/S9-011-DEF-050-Office只读预览.md` | 本记录。 |

未创建 `internal/adapter/postgres/dms/preview_repo.go`：预览直接复用现有 `GetDocument`（`dms.read` 授权及存在性检查）、`repo.GetVersion` 与 Blob `Open`，无需新增查询、数据库表、迁移或额外 Go 依赖（仅标准库与仓库既有包）。

### 应用层行为

- **授权与版本**：`Preview`/`OpenPreview` 先拒绝空主体（`ErrForbidden`，不落入既有 `authorize` 对空主体的开发态兼容），再调用 `GetDocument(ctx, docID, principalID)` 校验 `dms.read` 与文档存在；文档无版本或取版本失败沿用 DMS 领域错误。预览只查询 `CurrentVersion`，不调用任何写入业务方法。只读流程不创建业务审计记录，仅在 HTTP 层流式输出中断时 `slog.WarnContext`。
- **格式识别**：`detectPreviewFormat` 先取小写扩展名，空扩展名再按 Content-Type（可用带参数 MIME）回退。白名单：`pdf` 原生；`docx/xlsx/pptx/odt/ods/odp/doc/xls/ppt/rtf` 经转换器；`.docm/.xlsm/.pptm`、`txt/md`、图片等其余格式不进入转换器。原生 PDF 直接流式返回当前版本 Blob，`Cached=false`、不写缓存。Office 文件转换后的预览文件名安全改为 `.pdf` 后缀；不支持格式返回 `PreviewStatusUnsupported`、`reason` 与 `ErrPreviewUnsupported`。
- **默认参数**：命令 `/usr/bin/soffice`（`DefaultPreviewCommand`）；缓存默认 `<DMS blob 根>/previews`；单次转换（含排队）超时 30 秒；输出上限 `64 MiB`；并发 2；转换器缓存版本 `v1`。均可经 Option 覆盖：
  `WithPreviewCommand`、`WithPreviewConverter`、`WithPreviewCacheDir`、`WithPreviewTimeout`、`WithPreviewMaxOutputBytes`、`WithPreviewMaxConcurrency`、`WithPreviewConverterVersion`。`NewPreviewService(docs, opts...)` 独立创建配置后的服务；`(*Service).EnablePreview(opts...)` 为已有 DMS 服务注册配置并返回 `*PreviewService`；未显式注册时 `(*Service)` 的预览方法懒加载默认 `PreviewService`，因此无 `soffice` 的环境也能编译/运行单测和假转换器测试。
- **命令与环境安全**：`CommandConverter.Convert` 检查配置命令存在、为普通文件且具执行位；以 `exec.CommandContext(ctx, command, args...)` 参数数组执行，不经过 shell。参数含 `--headless --nologo --nodefault --nofirststartwizard --norestore --convert-to pdf --outdir <tempDir> <tempDir/input.<ext>>`。`cmd.Dir`、`HOME`、`TMPDIR` 指向私有临时目录，`PATH` 固定为 `/usr/local/bin:/usr/bin:/bin`，locale 固定为 UTF-8，不继承服务完整环境；stdout/stderr 分别由 4 KiB/8 KiB 限长缓冲收集，失败信息最多回传 512 字节 stderr 到内部错误（HTTP 不输出底层原因）。`WaitDelay=2s`。
- **临时目录与校验**：仅在取得信号量后准备缓存目录及版本子目录（`0700`），在缓存根下 `MkdirTemp(cacheDir, ".convert-*")` 并 `chmod 0700`，退出时 `RemoveAll`。从 Blob 复制到固定名 `input.<白名单扩展名>`（`0600`、`O_EXCL`），不向转换器提供原始 Blob 路径、真实文件名或用户可控 shell 字符串。转换前计算副本 sha256 必须等于版本记录；转换完成后再次流式哈希源 Blob 必须一致。转换输出必须位于临时目录内（不信任转换器返回路径）、`Lstat` 为普通文件（拒符号链接/目录）、大小 `0 < size <= 上限`、`%PDF-` 魔数，否则分别映射 `ErrPreviewFailed` / `ErrPreviewTooLarge`，不缓存。成功输出 `chmod 0600`、`fsync`、同文件系统 `os.Rename` 到 `<cacheDir>/<sanitizedVersion>/<sourceSha256>.pdf`。
- **缓存与并发**：缓存命中仅接受 `Lstat` 普通文件、`0 < size <= 上限`、`%PDF-` 魔数；不以损坏文件或符号链接作为命中。缓存 key 含源内容 sha256 与转换器版本，版本标签经净化（非法字符替换、去除首尾点、超长截断，空值回退 `v1`）且只作为单级目录名；升级 LibreOffice/字体后修改版本标签即可让旧缓存失效，不同版本缓存互不覆盖。`PreviewService.inflight` 以缓存路径为 key 对同一文档摘要+版本的单次转换去重：leader 返回 `cached=false`，等待者共享结果且 `cached=true`；失败结果只通知等待者、不落盘，后续请求可重试。`sem` 默认容量 2，限制真实转换数（含缓存命中前的并发处理）；等待者自身 ctx 取消只结束等待，不取消仍在工作的 leader，也不缓存错误。取消/超时/未取得信号量均返回包装的 `ErrPreviewUnavailable`。
- **错误语义**：格式不支持=`ErrPreviewUnsupported`；转换器缺失/不可执行/ctx 超时或取消/启动失败=`ErrPreviewUnavailable`；输出超过上限=`ErrPreviewTooLarge`；源摘要变化、Blob 读取失败、无效/空/非 PDF/越界输出、缓存写入失败等=`ErrPreviewFailed`。超时或失败后下一次可重试成功。

### HTTP 接口

| 方法与路径 | 行为 |
|---|---|
| `GET /api/v1/dms/documents/{id}/preview/meta` | 校验主体后调用 `Preview(ctx, id, principalID)`；成功返回 200 JSON `PreviewInfo`；不支持格式也返回 200 JSON（`status:"unsupported"` 带 `reason`）。 |
| `GET /api/v1/dms/documents/{id}/preview` | 校验主体后调用 `OpenPreview`；成功流式返回 `application/pdf`，`Content-Disposition: inline; filename*=UTF-8''<净化文件名>`，`X-Content-Type-Options: nosniff`，`Content-Security-Policy: default-src 'none'; sandbox`，`Cache-Control: private, no-store`，可选 `Content-Length` 与 `X-Preview-Source-SHA256`；处理结束关闭 reader。 |

错误码：未认证（启用认证后由 `h.authenticated` 统一返回）401 `unauthorized`；`invalid_actor` 400；`ErrInvalidInput` 400 `invalid_input`；`ErrForbidden` 403 `forbidden`；`ErrNotFound` 404 `not_found`；`ErrPreviewUnsupported` 415 `preview_unsupported`；`ErrPreviewTooLarge` 413 `preview_too_large`；`ErrPreviewUnavailable`/`context.DeadlineExceeded`/`context.Canceled` 503 `preview_unavailable`；其他/未知 500 `preview_failed`。仅 GET 路由；其他方法由 `ServeMux` 返回 405，不命中预览服务。文件名净化移除引号、控制字符、路径分隔符并回退 `preview.pdf`，再经 URL PathEscape，测试覆盖 CRLF/引号注入不能产生额外响应头。

## 3. 接线说明（供集成）

运行时路径由 `NewHandler` 在既有 DMS 路由注册之后添加以下分支即可；`h.dms` 的实际值已是 `*appdms.Service`，它通过新增方法满足 `DMSPreviewService`，无需修改 `Services`/`DMSService`/`Handler` 结构：

```go
// internal/adapter/httpapi/v1/handler.go，NewHandler 中 h.registerDMSRoutes() 之后
if preview, ok := h.dms.(DMSPreviewService); ok {
    h.registerDMSPreviewRoutes(preview)
}
```

启用认证时 `NewHandler` 既有逻辑已经用 `h.authenticated(h.router)` 包裹全部业务路由，预览端点自动处于 Bearer 认证之后；开发模式沿用 `requireActor`（有效 actor UUID，JWT 优先于 `X-Actor-ID`）。

最少 `main.go` 不需要新增代码：不调用 `EnablePreview` 时使用默认 `/usr/bin/soffice`、`<DMS blob 根>/previews`、超时/上限/并发/版本默认值。部署若需显式配置，建议在 `main.go` 创建 `dmsService` 后、开始服务前调用：

```go
// 可选：部署定制；默认值见上，未调用时同样可用。
dmsService.EnablePreview(
    appdms.WithPreviewCommand("/usr/bin/soffice"), // 或内网安装的 soffice 绝对路径
    appdms.WithPreviewCacheDir(filepath.Join(blobStore.Root(), "previews")),
    appdms.WithPreviewConverterVersion("libreoffice-<deployment-version>"),
    // 默认已为 30*time.Second / 64<<20 / 2，可按部署容量覆盖：
    // appdms.WithPreviewTimeout(30*time.Second),
    // appdms.WithPreviewMaxOutputBytes(64<<20),
    // appdms.WithPreviewMaxConcurrency(2),
)
```

`filepath` 已是 `main.go` 常用标准库依赖时可复用；如未导入需新增该 import（本切片未修改 `main.go`，由集成者接线）。独立构造场景可用 `appdms.NewPreviewService(dmsService, opts...)` 并把它传给 `registerDMSPreviewRoutes`。

## 4. 验证记录（2026-12-20）

| 验证项 | 命令/环境 | 结果 |
|---|---|---|
| 预览应用层测试 | `GOCACHE=$PWD/.gocache GOMODCACHE=$PWD/.tmp/gomod go test ./internal/app/dms/... -run 'Preview\|CommandConverter' -count=1` | PASS，12 个顶层预览测试及所有子测试通过（唯一一次初跑失败为测试脚本 `go vet` 的冗余条件，随后修正；定稿用例初稿未满足四眼复核，已改用其他成员 actor 后通过） |
| 应用层 + HTTP 包全量单测 | `go test ./internal/app/dms/... ./internal/adapter/httpapi/v1/... -count=1` | PASS：`ok github.com/huzibaile/metaweave/internal/app/dms 1.652s`、`ok github.com/huzibaile/metaweave/internal/adapter/httpapi/v1 0.525s` |
| 应用层竞态检测 | `go test -race ./internal/app/dms/... -run 'Preview\|CommandConverter' -count=1` | PASS：`ok github.com/huzibaile/metaweave/internal/app/dms 2.872s` |
| HTTP 预览测试枚举 | `go test -list 'Preview\|CommandConverter' ./internal/app/dms/... ./internal/adapter/httpapi/v1/...` | 23 个顶层测试：应用 12（`TestPreviewFormatDetection`、`TestPreviewCacheHitDedupAndReadOnly`、`TestPreviewTimeoutCancelAndRetry`、`TestPreviewConversionFailuresAreRetryableAndNotCached`、`TestPreviewRejectsOversizeInvalidAndEscapedOutput`、`TestPreviewAuthorizationAndMissingDocuments`、`TestPreviewLeavesLockedAndFinalizedStateUntouched`、`TestPreviewBoundsConcurrentConversionsWithDefaultSemaphore`、`TestPreviewCacheNamespacesAreSanitizedAndVersioned`、`TestServiceEnablePreviewExposesPreviewInterface`、`TestCommandConverterUsesArgvFixedEnvironmentAndSafePaths`、`TestCommandConverterMissingNonexecTimeoutAndStderrLimit`）+ HTTP 11（认证/JSON/PDF 头/转义/错误映射/只读路由/nil 安全等） |
| 本机转换器检查 | `command -v soffice`；检查 `/usr/bin/soffice` | 两者均不存在。**真实 office 转换未在本机验证，需部署环境安装 soffice**；测试以假 Converter 与临时 `sh` 假 `soffice` 脚本验证 `exec.CommandContext` 参数数组、固定环境、缺失/不可执行、超时终止、stderr 限长，不依赖真实 LibreOffice。 |
| 文档链接与 Go 注释门禁 | `go run ./scripts/linkcheck`；`go run ./scripts/commentcheck` | 均通过（exit 0，`comment check passed`），新增 ADR/S9 的相对链接有效。 |
| 数据库/迁移/依赖 | 未新增仓储/迁移；`git status` 对照 | 无数据库变更、无新增第三方依赖；复用既有 PostgreSQL 仓储读接口与本地 Blob。未运行真实 PostgreSQL 集成、全仓 `make check`、前端/E2E（与本切片无共享改动，且真实转换待部署环境）。 |

### 测试覆盖要点

- `TestPreviewFormatDetection`：docx/xlsx/pptx/odt/ods/odp/doc/xls/ppt/rtf、大写扩展名、Content-Type 回退（含参数）、原生 PDF（扩展名/MIME）、Markdown/纯文本/图片/宏格式不支持。
- `TestPreviewCacheHitDedupAndReadOnly`：同一源并发请求只转换一次且所有调用方得到正确流；命中缓存不增加转换次数且 `cached=true`；仓库/审计只读接口调用次数符合预期，锁/定稿状态保持。
- `TestPreviewTimeoutCancelAndRetry`、`TestPreviewBoundsConcurrentConversionsWithDefaultSemaphore`：默认并发 2 时第三个转换必须等前两个释放名额；超时/取消在限制内结束、清理临时目录、不缓存，重试成功。
- `TestPreviewConversionFailuresAreRetryableAndNotCached`：转换错误后重试成功；无效 PDF 输出、空输出、缺失转换器命令分别失败且不缓存，缺失命令映射不可用。
- `TestPreviewRejectsOversizeInvalidAndEscapedOutput`：输出超上限返回 `ErrPreviewTooLarge` 且不缓存、重试成功；输出路径逃出临时目录或为符号链接被拒；64 MiB 阈值通过 Option 缩小在单测中验证。
- `TestPreviewAuthorizationAndMissingDocuments`：空主体被拒；无 `dms.read` 者不触发转换；不存在文档/版本映射既有领域错误；有权限主体透传授权。
- `TestPreviewLeavesLockedAndFinalizedStateUntouched`：对已锁定/已定稿文档预览前后完整 `Document` 快照（锁、定稿、当前版本、状态、更新时间等）相同，且审计/写入方法零调用；这里只读保证不替代既有的写状态机约束。
- `TestPreviewCacheNamespacesAreSanitizedAndVersioned`：含 `../` 与空格的转换器版本不能逃出缓存根，规范为单级隐藏安全目录；同一 sha256 在不同转换器版本下分别缓存且不互相覆盖，切回旧版本命中旧缓存、不重复转换。
- `TestServiceEnablePreviewExposesPreviewInterface`：`EnablePreview` 配置透传到 `(*Service).Preview/OpenPreview`；未配置时默认懒加载路径可编译（fake converter 显式注入场景）。
- `TestCommandConverter...`：真实启动假脚本验证 argv 分参数（含含空格路径仍作为单参数）、环境白名单化（不含秘密环境变量）、工作目录/HOME/TMPDIR、缺失/非可执行文件、ctx 超时后进程终止、stderr 超长截断且失败不缓存等。
- HTTP 11 项：令牌主体覆盖伪造 actor、Context 与 id/principal 透传、元数据 JSON 字段包括 `reason` 省略/存在、unsupported 元数据 200、PDF 响应头、恶意 filename 的 RFC 5987 转义与无 CRLF 注入、nil reader/info 防护、401/403/404/415/413/503/500 映射且错误不泄漏内部原因、reader 正常/错误路径关闭、普通路由只接受 GET、空 service 不注册路由、nil Handler/Service 注册安全。

## 5. 已知边界、部署前置与后续

- **真实转换待验证**：本机没有 `soffice`，未生成真实 Office→PDF 样例做保真/吞吐测试，也未验证生产安装的 LibreOffice 版本对复杂 xlsx 公式图表、pptx 字体/版式、旧 `.doc/.xls/.ppt` 的转换效果。上线前在部署环境安装受维护的 LibreOffice（含中文/CJK 字体），确认 `soffice --headless` 能以服务账户读取私有临时目录并写出 `input.pdf`，用真实 docx/xlsx/pptx/odt/ods/odp/doc/xls/ppt/rtf/PDF 冒烟后再开放给用户；本次不声称真实 office 转换已验证。
- **转换器安全边界**：LibreOffice 解析不可信文档是高风险攻击面；`--nologo/--nodefault/--nofirststartwizard/--norestore`、headless、最小环境和限时/限流不是强沙箱，也不能保证宏绝不执行。生产必须使用内网隔离、专用低权限账户/容器、禁用宏与可信位置、限制目录与出网、CPU/内存/磁盘配额、内核/进程隔离，仅提供临时副本；优先将 `PreviewConverter` 接到受控的内网转换容器/微虚机，不把服务进程的数据库凭据暴露给转换器。密码文档/损坏文档按转换失败（503/500）提示，不提供解密。
- **资源边界**：64 MiB 是转换完成后/缓存命中时的大小拒绝阈值，不是转换期间的磁盘配额，转换器可能先写满临时盘；信号量每实例独立（容量默认 2），多实例各有限流、缓存不共享锁（共享卷原子 rename 可避免半文件读取）；超时终止直接子进程，包装脚本/子进程树应由容器或 systemd 作用域兜底。失败/超时不缓存，用户可重试。
- **缓存生命周期**：预览缓存没有自动 TTL/容量淘汰，命中后长期复用直到整目录清理；部署需监控 `<DMS_BLOB_DIR>/previews` 磁盘占用并按保留策略清理或重建。预览缓存不参与 DMS 业务备份恢复一致性。
- **语义与体验**：仅当前版本只读 PDF/元数据；不支持在线编辑、批注、表单或保真保证；元数据 unsupported 返回 200 是给 UI 的可判状态，PDF 端点同样是 415 的明确错误。HTTP 未改前端查看器，UI 接入另行安排。预览缓存可随时整体删除重建，不进入备份/审计范围。
- **治理**：只实现只读预览后端，不更改锁、定稿、检出/检入、版本/索引/审计语义，不在登记册中将 DEF-050 全部标为关闭；在线编辑与是否关闭完整 DEF-050 留给产品/架构决策。ADR 编号采用集成方更正的 ADR-065，实施记录采用 S9-011；未创建或修改旧编号文件。
