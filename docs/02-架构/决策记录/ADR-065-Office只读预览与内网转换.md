# ADR-065：Office 只读在线预览与内网 headless 转换

- 状态：已接受（仅只读预览后端切片；在线编辑不在本决策范围）
- 日期：2026-12-20
- 决策者：架构负责人、开发负责人
- 关联：[S9-011 DEF-050 Office 只读预览实施记录](../../09-实施/S9-011-DEF-050-Office只读预览.md)、[暂缓工作登记册](../../00-治理/暂缓工作登记册.md) DEF-050、既有 DMS 多版本/检出/锁/定稿状态机

## 背景

DEF-050 登记的是「Office 文档在线预览与在线编辑」。首期只需要让有文档读权限的成员在线查看当前版本的只读 PDF，不引入在线协同编辑，也不改变文档编辑仍走「检出 → 本地编辑 → 检入」的既有约束。DMS 的 Blob 必须留在内网；直接把原始文件交给公网在线转换服务、在服务进程中拼接 shell 命令或把转换结果无界写入缓存均不可接受。

## 决策

1. **只读预览，不提供编辑**：新增 `GET /api/v1/dms/documents/{id}/preview`（PDF 流）与 `GET /api/v1/dms/documents/{id}/preview/meta`（预览元数据）。读取对象始终是文档的 `CurrentVersion`；预览不创建版本、不改文档当前版本/状态、不检出/锁定/解锁/定稿/重开、不改搜索索引、不写业务审计。文档编辑继续沿用既有检出—本地编辑—检入与锁/定稿状态机；本决策不冻结或改动这些语义。
2. **鉴权与访问校验复用 DMS**：预览入口要求非空已认证主体，先经现有 `GetDocument(ctx, docID, principalID)`（内部复用 `authorize(..., "dms.read")`）；文档不存在返回 404，无读权限返回 403，未携带有效凭据由 HTTP 层返回 401。转换器无权访问 DMS 数据库、Blob 目录或会话凭据。
3. **可插拔转换器，首选内网 LibreOffice headless**：领域服务定义 `PreviewConverter` 接口；生产实现 `CommandConverter` 默认执行可配置的 `soffice` 命令（默认 `/usr/bin/soffice`），通过 `WithPreviewConverter` / `WithPreviewCommand` 注入，测试与无 soffice 环境注入假转换器或假脚本。只做本地、内网部署的 LibreOffice 转换，不调用第三方或公网 SaaS；不支持格式直接在服务层拒绝，不调用转换器。
4. **转换进程边界**：
   - 仅当命令绝对/配置路径是存在、普通且可执行的文件时才运行；使用 `exec.CommandContext` 参数数组，不经过 shell，不拼接文件名、标题或用户可控字符串为命令。
   - 固定参数 `--headless --nologo --nodefault --nofirststartwizard --norestore --convert-to pdf --outdir <私有临时目录> <固定输入路径>`；子进程最小化环境（固定 `PATH`，`HOME`/`TMPDIR` 指向私有临时目录，固定 UTF-8 locale），stdout/stderr 仅保留有限字节（分别 4 KiB / 8 KiB）进入内存。
   - 输入从 Blob 复制到缓存根下的私有临时目录（`0700`，`os.MkdirTemp(cacheDir, ".convert-*")`），文件名固定为 `input.<白名单扩展名>`，不把原始 Blob 路径、文件名或用户输入交给转换器；不将 Blob 或其访问地址发往外网。
   - 转换器返回路径必须位于该临时目录内；输出必须是非空、非符号链接的普通文件，首 5 字节为 `%PDF-`，且不超过输出上限（默认 64 MiB）；转换完成后重新读取源 Blob 校验 sha256 与版本记录一致。任一校验失败都丢弃临时目录，不写缓存。
   - 单次转换（含排队）受 context 超时控制（默认 30 秒）；调用方取消或超时由 `CommandContext` 终止子进程，`WaitDelay` 限制定时回收等待；转换失败、超时、取消、超限、校验失败均不缓存，下一次请求可重试。
   - 默认最多同时运行 2 个转换（可配置），由进程内信号量限制；同一缓存 key 的并发请求只启动一个转换，其余请求等待并共享结果，不重复占用转换名额。
5. **按内容摘要与转换器版本缓存**：只支持转换的 Office 格式走 `<受控缓存根>/<转换器版本安全目录>/<sha256>.pdf`（默认根为 `<DMS_BLOB_DIR>/previews`，版本标签默认 `v1`，可经 `WithPreviewConverterVersion` 指定）。缓存目录按 `0700` 准备，结果文件 `0600`、`fsync` 后从同文件系统的临时文件原子 `rename` 到最终路径。缓存命中只接受普通文件（不接受符号链接）、大小合理且具 `%PDF-` 魔数的文件；损坏缓存不作为命中。缓存内容不进数据库，不产生迁移，清理可独立删除预览目录。已有 PDF 直接返回原始 Blob 流，不调用转换器也不写入缓存。
6. **支持格式与输出契约**：
   - 转换支持：`docx/xlsx/pptx/odt/ods/odp/doc/xls/ppt/rtf`；识别先按文件名扩展名，扩展名为空时按 Content-Type 回退（另含 PDF 及这些 Office MIME 类型）。文件扩展名匹配优先于 MIME；`.docm/.xlsm/.pptm` 等宏启用格式不在白名单，按不支持处理。
   - 原生 `pdf` 直接只读返回；`txt/md/图片` 等其余格式返回 `status: "unsupported"`。元数据端点返回 200 JSON（含 `reason`）；PDF 端点返回 415 `preview_unsupported`。不支持不是转换失败，不缓存也不消耗转换并发。
   - 元数据 `PreviewInfo` 字段：`documentId`、`versionNo`、`sha256`、`status`（`ready`/`unsupported`/`failed`）、`format`（`pdf`）、`filename`、`size`、`cached`，失败/不支持时附 `reason`。PDF 端点返回 `application/pdf`、`Content-Disposition: inline`（RFC 5987 `filename*`，文件名净化为安全 basename）、`X-Content-Type-Options: nosniff`、`Content-Security-Policy: default-src 'none'; sandbox`、`Cache-Control: private, no-store`，可带源摘要与长度响应头。
   - 错误映射：401 未认证；`not_found`→404；`forbidden`→403；`invalid_input`→400；`preview_unsupported`→415；`preview_too_large`→413；转换器不可用/超时/取消→503 `preview_unavailable`；其他内部/转换输出失败→500 `preview_failed`，不向客户端泄漏底层 stderr 细节。
7. **配置与接线**：`NewPreviewService(docs, opts...)` 支持 `WithPreviewCommand`、`WithPreviewConverter`、`WithPreviewCacheDir`、`WithPreviewTimeout`、`WithPreviewMaxOutputBytes`、`WithPreviewMaxConcurrency`、`WithPreviewConverterVersion`；已有 `*Service` 可用 `(*Service).Preview/OpenPreview` 懒加载默认配置，或在启动时 `EnablePreview(opts...)` 注入配置。HTTP 侧提供 `Handler.registerDMSPreviewRoutes(svc)`，不新增 Handler 字段；由 `NewHandler` 对 `h.dms` 做 `DMSPreviewService` 类型断言后注册。`Services.DMS` 与既有 `DMSService` 接口无需改动。默认配置不要求 `main.go` 额外接线；生产如需指定命令、缓存目录或 LibreOffice 升级后的转换器版本，再在 `main.go` 创建 `dmsService` 后调用 `EnablePreview`。

## 被否决的备选

- **公网 SaaS/浏览器端 Office 转换或预览**：原始文档会离开内网，违反 Blob 边界与保密要求；外部可用性也不受本系统控制。
- **服务端拼接 shell 命令调用 `soffice`**：用户可控的文件名、标题或 MIME 可造成命令注入；改用参数数组并固定输入/输出名。
- **直接把原始 Blob 路径交给 LibreOffice / 以 Blob 目录作为工作目录**：转换器可遍历其他文档且工作目录污染会触及原始存储；改为仅提供私有临时副本。
- **缓存只按 sha256，不带转换器版本**：升级 LibreOffice/字体或安全修复后仍会命中旧 PDF，无法安全失效；纳入转换器版本标签并将标签净化为缓存根内的单级目录名。
- **在数据库中建预览表或任务队列**：只读切片不需要持久化任务状态，文件缓存 + 进程内单飞去重已足够；不新增迁移、仓储或后台 worker。
- **引入在线编辑/协同或自动检出**：改变既有编辑状态机与锁/定稿语义，超出 DEF-050 本期只读切片；保持只读端点为纯查询。
- **把转换实现塞进现有 `service.go`/`handler.go`**：会与正在进行的 DMS 改动冲突；通过新文件、Option、新接口方法及注册函数隔离。

## 影响与边界

- **不改变既有业务**：文档/版本/锁/定稿字段、审计记录、索引与 Blob 原文件均不被预览修改；已有 PDF 返回原文件，不重新编码或水印。预览权限等同于 `dms.read`，不引入新的细粒度权限。
- **LibreOffice 是解析不可信文档的进程**：`--nodefault --nologo --nofirststartwizard --norestore` 及独立最小环境只是启动/配置卫生，不等同于安全沙箱，也不承诺绝对不执行宏或不被恶意文档利用。部署前置条件：仅在内网隔离主机/容器或专用低权限账户运行转换进程，限制其可读写的目录（仅临时目录与缓存）、CPU/内存/进程数/磁盘配额，禁止出网，采用受维护的 LibreOffice 版本，并通过发行版配置/打包策略禁用宏、可信位置与外部链接更新；不可在持有数据库凭据或 Blob 根目录的生产进程中以高权限运行任意文档转换而不加隔离。若后续需要更强隔离，可在同一 `PreviewConverter` 接口后替换为独立容器/微虚拟机转换服务（仍须内网、仍不得发送 Blob 出内网）。
- **转换能力与保真度限制**：受密码保护/加密文档不支持（按转换失败处理）；复杂排版、嵌入字体、图表、宏、外部链接、超大表格/演示文稿不保证与桌面 Office 完全一致；不提供在线编辑、批注、表单填写或导出。只对当前版本预览，历史版本沿用既有下载接口。
- **资源与一致性的边界**：64 MiB 上限在转换完成后以文件大小检查，stdout/stderr 内存有界，但转换期间的输出文件可能暂时写满临时目录；必须由部署层配额/磁盘监控配合。进程内并发信号量仅约束单实例；多实例部署各自限流，缓存为每实例/共享卷本地文件，不做跨实例去重。转换前后校验捕获源文件内容变化，若极端情况下数据库版本元数据在两次读取间切换，本次结果不外泄，下一次按当前版本重新解析。`CommandContext` 默认终止直接子进程；若 `soffice` 包装脚本未 `exec` 或派生后台子进程，部署应使用直接启动且受进程组/容器生命周期管理的命令。超时不缓存；偶发失败需客户端重试。
- **兼容性/依赖**：只使用 Go 标准库与仓库既有包，无新增第三方库；无数据库 schema 变更、无新增持久化业务表、无前端变更。HTTP 端点为新增只读 GET，不影响既有 `/dms` 路由。

## 关闭证据

- 实现：`internal/app/dms/preview.go`、`internal/adapter/httpapi/v1/dms_preview_handler.go`。
- 测试：`internal/app/dms/preview_test.go`、`internal/adapter/httpapi/v1/dms_preview_handler_test.go`。
- 验证记录见 [S9-011](../../09-实施/S9-011-DEF-050-Office只读预览.md)；本机未安装 `soffice`，真实 LibreOffice 转换未在本机验证，上线前须在部署环境完成安装与冒烟。
- 范围说明：本 ADR 仅关闭 DEF-050 的只读预览后端设计问题；在线编辑及是否关闭暂缓登记册中的完整 DEF-050 由产品/架构另行决定。
