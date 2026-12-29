# ADR-054：UI Schema 契约扩展与列表布局

- 状态：已接受
- 日期：2026-12-17
- 决策者：产品负责人、架构负责人、开发负责人
- 关联：[REQ-WEB-001](../../01-产品/Web前端与元数据驱动UI.md)（WEB-003）、ADR-014（索引条目：UI 使用后端 UI Schema 与独立渲染器）、[ADR-053](ADR-053-前端技术栈.md)、[S9-002](../../09-实施/S9-002-Web前端与元数据驱动UI.md)

## 背景

ADR-014（决策记录索引）冻结的 UI Schema 只包含字段定义与少数字段级元数据（`formula`、`readPermission`、`writePermission`），没有列表页默认列、默认排序、分页和筛选信息，也没有字段顺序、默认值、引用目标和弃用标记。前端只能猜布局或为每个资源写专用页面，无法满足 [REQ-WEB-001](../../01-产品/Web前端与元数据驱动UI.md) WEB-003 “非 DMS 资源零代码渲染”的验收口径。

WEB-003 要求在**不破坏既有契约**的前提下做一次契约扩展并留下 ADR。本决策只扩展已有 `GET /schema/{namespace}/{resource}` 与 `GET /schemas` 的 JSON 形状；不新增资源端点，不改包/字段的写模型，不改发布快照机制。

## 决策

1. **UI Schema 顶层新增三个只读投影字段**（均由服务端从已发布快照派生，不落库）：
   - `namespace`、`resource`：调用方路由所需的逻辑坐标。`resource` 等于资源 `logicalId`；两者不同时省略（`omitempty`），列表端点为每个条目补齐。
   - `list`（`UIListSchema`）：`{ "columns": string[], "sort": string, "pageSize": number, "filters": string[] }`。
   - `form`（`UIFormSchema`）：`{ "fields": string[], "formula": string[] }`；`formula` 仅列出供只读展示的公式字段，按字段顺序。
2. **字段级新增四个元数据**（ echoed 自已发布字段）：
   - `sortOrder`（int）：字段顺序；`fields` 数组本身按 `sortOrder` 稳定排序。
   - `referenceResourceId`：引用字段的目标资源 ID（字符串 ID，不是名称；前端再通过已发布 Schema 清单解析目标坐标）。
   - `defaultValue`：创建表单的默认值（字符串原样透传，由前端按字段类型转成控件初始值）。
   - `deprecated`：弃用字段不进入 `form.fields` / `form.formula`，也不进入默认列表列与筛选。
3. **布局引用字段名，不复制定义**：`list.columns`、`list.filters`、`form.fields`、`form.formula` 都只是 `fields[].name` 的引用。字段定义只存在 `fields` 一处，避免两套真源漂移。
4. **默认布局由服务端确定性派生**（包定义暂不提供布局覆盖入口，避免新增未冻结的包 Schema 字段）：
   - `sort` 固定为 `-created_at`，`pageSize` 固定为 `20`；取值仍由 `GET /data/...` 的 `sort`/`limit` 参数接受（`-` 前缀表示倒序）。
   - `columns`：按字段顺序，取最多 4 个「非 `text`、非 `formula`、无 `readPermission`」的字段；若一个都没有，则取前 4 个满足「非弃用、非公式、无 `readPermission`」的字段。
   - `filters`：按字段顺序，最多 2 个适合等值筛选（string / boolean / date / datetime / integer）且无 `readPermission` 的字段。前端把它们渲染为 `filter.<字段名>` 查询参数。
   - 有 `readPermission` 的字段默认不出现在列表列与筛选中，避免在权限确认前泄露；前端对已声明权限的字段仍逐项调用 `GET /decisions` 后才显示/可编辑。
5. **前端的消费约定**：
   - 通用 `ResourceListView` / `ResourceFormView` 只读 UI Schema 与 `GET /data` / `GET /actions` 的响应，不包含任何资源名或命名空间特判。DMS 专用界面（[S9-002](../../09-实施/S9-002-Web前端与元数据驱动UI.md)）独立于该渲染器。
   - `deprecated` 字段不进表单与提交载荷；`formula` 字段只读，本地用 WEB-006 的 TS 求值器预览，保存结果仍以服务端重算为准；`referenceResourceId` 字段用引用选择控件，选项来自目标资源的列表接口。
   - 新增的 JSON 键均为附加字段；旧客户端忽略未知键，属于向后兼容的小版本扩展，不提升 API 主版本。
6. **契约的消费侧类型**由 `web/src/api/types.ts` 手工镜像并在类型检查中校验（`vue-tsc` 是 `make check` 的门禁之一）；Go 侧使用同一份 `UISchema` 结构体输出，不做第二套 DTO。

## 已考虑并放弃的备选

- **把列表布局放进包定义（新增 `ui.list` 等包字段）**：需要修改包校验、发布快照与所有样板包，还要先冻结面向实施人员的布局描述语言；WEB-003 当前只需要一个通用默认布局即可验收，先用派生默认值，布局可配置留待 DEF-034 / 可视化设计器决策。
- **由前端硬编码默认列（取前 N 个字段）**：每个界面都需要重复实现且列定义会随字段增删悄悄变化；把派生逻辑放在服务端单一实现，前端只消费。
- **在 UI Schema 中嵌入完整的字段定义副本**：会与 `fields` 形成两套真源；采用名称引用。
- **在 UI Schema 中嵌入权限判定结果**：权限是请求者相关的，Schema 是租户/资源级可缓存投影；继续用逐权限点 `GET /decisions` 在请求时判定。

## 后果

- UI Schema 契约新增 3 个顶层键、每字段 4 个键；`GET /schema/{ns}/{resource}`、`GET /schemas` 与 Go `metadata.Service` 的测试同步覆盖。
- 默认列/筛选是确定性派生规则而不是用户可配置布局；需要定制布局时由后续设计器需求迭代本 ADR，不视为契约变更。
- `readPermission` 字段默认不进列表，降低了未授权泄露面，但也意味着带读权限的字段需要在详情/表单逐项授权后才展示。
- 有默认值或引用字段的通用资源可以零代码得到创建表单初值与引用选择；引用候选若目标 Schema 未发布则给出稳定提示而不是静默空列表。
- 视觉/交互组件库仍被 Element Plus 适配层隔离（ADR-053），UI Schema 本身不依赖任何组件库类型。

## 验证

- `internal/app/metadata/service_test.go`：扩展字段与默认布局派生、弃用字段排除、字段顺序。
- `web/e2e/generic.spec.ts`：虚构的 `e2e_inspection/inspection_order` 资源仅靠 UI Schema 渲染列表与表单，验证列/筛选/排序/分页参数来自 `list`，创建请求带 `Idempotency-Key`。
- `make check` 中的 `vue-tsc` 保证前端类型与契约一致；共享 golden（WEB-006）另行保证公式语义一致。
