# ADR-070 DMS 文档多归属引用

> 文档编号：ADR-070　状态：已接受　决策日期：2026-12-20　关联：DEF-052、[ADR-052](ADR-052-项目文档多版本管理.md)、[ADR-059](ADR-059-DMS文档全文检索.md)

## 背景

项目文档常需同时服务多个模块/项目：例如《接口设计规范》主归属架构项目，同时被采购项目与设备项目引用。若复制文档会产生多份正文、版本与锁，违背“单一事实来源”；若把 `dms_node` 改成多对多则要重写全部版本、锁、定稿与检索假设。

## 决策（按项目负责人批准的默认口径）

1. **主归属唯一**：保留 `dms_document.node_id` 作为唯一主归属节点，文档 ID、版本序列、当前版本、检出锁、定稿状态与全文检索索引均全局唯一，全部既有端点语义不变。
2. **引用边独立成表**：新增 `dms_document_link(document_id, node_id, linked_by, linked_at)`，复合主键 `(document_id,node_id)`；`document_id` 随文档级联删除，`node_id` 使用 `ON DELETE RESTRICT`，服务层删除节点前计数并返回 `node_not_empty`。
3. **引用不改变归属**：创建引用要求 `dms.write`，目标必须是文档节点而非空间/项目根或文档主归属；重复引用幂等返回已有边；写审计 `dms.document.link` / `dms.document.unlink`。移出引用只删边，不删文档与任何版本；不存在的引用移出返回 404。
4. **节点文档列表合并视图**：`GET /dms/documents?nodeId=` 返回主归属文档（`linked=false`）与引用文档（`linked=true`，`nodeId` 仍为主归属节点），引用文档读取当前版本、上传/回滚/定稿/检出全部作用于同一文档；列表先去重再按更新时间排序。
5. **检索/模板不扩边**：全文检索仍按命中所在节点返回主归属，不为每条引用边重复命中；引用文档的版本索引随主文档当前版本更新，链接本身不写索引。不引入权限继承（能读节点即可读其引用列表，但文档内容仍逐个经 `dms.read` 与数据范围授权）。
6. **不做**：多主归属、按引用覆盖文档权限、引用级备注/排序、文件夹/树节点共享权限、文档内容副本同步。

## 接口

| 方法 | 路径 | 权限 | 响应 |
|---|---|---|---|
| GET | `/api/v1/dms/documents/{id}/links` | `dms.read`（目标文档存在） | `200 {"links":[DocumentLink...]}` |
| POST | `/api/v1/dms/documents/{id}/links` | `dms.write` | `201 DocumentLink`；已存在幂等返回原记录；非法目标/主归属 400 |
| DELETE | `/api/v1/dms/documents/{id}/links/{nodeId}` | `dms.write` | `200 {"unlinked":true,"documentId","nodeId"}`；无引用 404 |

`DocumentLink`：`{documentId,nodeId,linkedBy,linkedAt}`；`DmsDocument` 新增可选 `linked` 布尔。

## 后果

- 正向：零数据迁移复制；版本、锁、定稿、检索一致性自然保持；节点误删被数据库外键与服务层双重保护。
- 代价：引用节点删除前需先移出引用；引用列表随节点文档数增长，按 `(node_id, linked_at)` 索引；无引用级独立元数据。需要这些能力时另立 ADR。
