# AI 协同开发 Token 与协作效率优化方案

> 版本：v1.0 定稿（2026-12-31，R0 批准）
> 配套规范：GOV-AI-001 v0.5.0
> 适用环境：Mac 本地需求、开发、测试与 UAT 闭环；N100 仅承接批准后的正式版
> 阅读对象：R0 管理者、R1～R6 岗位及后续接手人员

## 导读：这次到底改什么

昨晚的数据说明，问题不是简单的「模型不够贵、套餐不够大、子代理太多」，而是**主会话过长、少数缓存冷启动、工具大输出反复回传，以及并行开发前没有把公共决定写清楚**。四个开发子代理反而以较小上下文、较短周期交出了高质量结果。优化方案因此把重点放在四件事：

1. **主会话减肥**：主控只拆活、派活、只读核验证据、维护滴答与汇报拍板，严禁亲自写代码/脚本、多步调试或执行部署；技术工作都交给 R1～R6 独立岗位实例，大输入先由前置守卫拦截并按需读取。
2. **并行先定公共契约**：底座和强耦合决定先单线完成或冻结成不超过 2KB 的接口微契约卡，再并行做解耦模块，减少集成返工。
3. **质量由脚本证据说话**：开发先自测，R5 用干净实例独立验收，新增测试必须证明「旧代码失败、新代码通过」，老测试必须继续通过，AC 不允许空骨架。
4. **Mac 闭环后再上正式服务器**：需求、PRD、开发、自测、R5 验收和 R0 人工 UAT 全部在 Mac 本地完成；R0 明确批准正式版后，才由参数化 `deploy.sh` 部署 N100。

本方案既给出流程，也给出模型、缓存、工具、复盘和安全纪律。第 1、2 章解释为什么这样改；第 3～7 章是执行规则；第 8 章用于核对落地状态。

---

## 第 1 章 今日暴露的真实问题与数据证据

### 1.1 限流发生在主会话膨胀之后，不是开发子代理交付失败

04:20 左右，Kimi 5 小时窗口触发限流：T-003 的 `agent-16` 运行 14 分 34 秒后退出，三模块集成的 `agent-17` 运行 4 分 29 秒后退出，错误均为 `5-hour usage limit`。这两个任务是被窗口余量中断，不能据此推断其代码能力或任务拆分失败。

[Kimi Code 官方会员说明](https://www.kimi.com/code/docs/en/kimi-code/membership.html)明确：各档会员都有 5 小时滚动窗口和月度总池；CLI、桌面端、其他登录设备、第三方工具与 API Key 共享同一会员额度。换言之，Max/Ultra 等更高档位也不是无限池，桌面主会话、子代理和其他客户端会共同消耗同一窗口。官方配置文档的 `loop_control` 规则还意味着 Auto Review、配额型 429 等不可恢复错误不会被无限重试；当前 `max_attempts_per_step=3` 只是限制临时故障的单步重试，不是给正常开发设 3 步上限，更不能靠空重试熬过限流。

**管理结论**：限流时先停止向同一池继续派活、查官方余量并保存现场；不要把「再试一次」当恢复策略，也不要只看到子代理退出就增加套餐。

### 1.2 `wire.jsonl` 实证：主会话是最大吞吐源

统计时必须区分 `usageScope='turn'` 的主循环调用与 `usageScope='session'` 的标题、摘要等辅助调用。否则会误判模型分工，也无法定位真正的窗口压力。

| 对象 | 调用/步数 | 上下文与吞吐 | 交付或现象 |
| --- | ---: | --- | --- |
| 主会话 `main`，`k3.2-flash` 主循环 | 549 次 turn | 平均每次约 39.9 万 tokens；峰值 78.8 万；累计 cacheIn 2.133 亿、freshIn 579 万 | 峰值贴近 1M × 0.75≈78.6 万的自动压缩阈值，长历史被反复送入模型 |
| 同一主会话的 session 辅助调用 | 464 次 | cacheIn 3,374 万 | 辅助调用也消耗窗口，不能与主循环混为一谈 |
| PM-003，`agent-12` | 75 步 | cacheIn 9.05M；峰值 16.3 万 | 41 个用例通过 |
| PM-005，`agent-11` | 79 步 | cacheIn 9.37M；峰值 18.7 万 | 51 个用例通过 |
| PM-004，`agent-15` | 76 步 | cacheIn 8.19M；峰值 15.8 万 | 87 个用例通过 |
| PM-006，`agent-13` | 49 步 | cacheIn 5.22M；峰值 14.8 万 | 52 个用例通过 |

四个 k3 开发子代理 cacheIn 合计约 3,000 万，主会话主循环约为其 **7 倍**。四个模块平均每个约 50～60 分钟完成并一次全过，说明「小上下文、明确边界、独立 worktree、脚本自测」的开发形态是有效的。

这里有两个容易误读的地方：

- cacheIn 大不等于每次都重新付费计算，但它仍反映请求体规模、窗口压力与反复传输；不能因缓存便宜就忽略 2.133 亿总吞吐。
- 1M 上下文是容量上限，不是推荐使用目标。接近 80 万才自动压缩，既积累大量历史，也增加注意力稀释和一次冷启动的重算基数。

因此第一优先级是压缩主会话职责和上下文，而不是削减已经表现良好的开发子代理。

### 1.3 OpenCode 打穿窗口的真相：老实例失控，不是 $10 套餐必然不够

23:44～02:33 的 CSV 共 254 条请求，全部为 OAuth 请求，均无 `serviceAPIKeyID`，即都属于 Kimi Code 自己发起的请求。分组结果如下：

| 模型/实例形态 | 请求与输入 | 折后费用 | 关键诊断 |
| --- | --- | ---: | --- |
| `deepseek-v4-pro` | 185 次成功请求；含缓存输入 4,560 万 tokens；平均 24.6 万、峰值 42.4 万 | $2.51 | 金额不大，却可打穿 5 小时窗口；费用与窗口余量不是同一口径 |
| 老 R5 `agent-3` | 连环 resume 三轮，共 166 步；峰值 42.4 万；cacheIn 4,299 万 | 包含在上行 | 长历史跨阶段 resume 是主要异常来源 |
| R6 Flash | 55 次；平均上下文约 8 万 | $0.07 | 小上下文实例成本与窗口压力都可控 |
| `-fast` 变体 | 7 次；freshIn 183 万 | $0.56 | 缓存未命中与变体切换代价很高，少量请求也产生大量新输入 |
| 全新干净 R5 `agent-18` | 跑 18 分钟；峰值上下文低于 6 万 | 约用 6% OpenCode 5h 窗口 | 同套餐下，干净实例能够高效完成工作 |

刚换 Pro 跑批的干净实例也同样可控。结论是：**OpenCode $10 按月套餐在当前工作方式下够用，问题是上下文失控，不是套餐天然太小。**后续仍应按官方 `/v1/usage` 的实际余量调度，不能用「只花了 $2.51」推导还能跑多久。

### 1.4 缓存整体 97.30%，真正要治理的是少数异常失配

主会话缓存深挖使用更宽的 601 次 turn 审计样本，其中 558 次为健康追加，整体命中率 **97.30%**，健康追加平均 freshIn 仅 2,447 tokens。上一节 549 次是固定主循环/模型筛选口径，本节 601 次是缓存异常审计口径，两者不能直接混算比例。

异常集中在 **12 次 freshIn>3 万**的调用：合计 freshIn 431 万，约贡献全部 freshIn 的 70%，单次命中率瞬间跌到 2%～8%。这正说明只看全天平均 97.30% 会掩盖少数大额浪费。

| 异常来源 | 实测表现 | 机理与对策 |
| --- | --- | --- |
| 隔 1～3 小时后用户再次发送 `turn.prompt` | 最高单次 freshIn 64.15 万 | 服务端缓存 TTL 已过，整段长历史重新 prefill；缩小基础上下文，久置后带 NOTES 开新实例 |
| `tools.settled` / `llm.tools_snapshot` 工具列表变化 | 紧跟一次 53.69 万失配 | 工具定义位于上下文前部，装卸工具会破坏前缀；会话开始一次载齐，途中不换 |
| `config.update` | 紧跟一次 17.33 万失配 | 配置变化影响会话前缀或行为；规则集中修改并冻结，不在任务中途调参 |
| 切换到 `kimi-for-coding` 等其他模型 | 缓存不共享 | 换模型或 effort 都需重新计算；同一会话固定模型与思考强度 |

[官方模型文档](https://www.kimi.com/code/docs/en/kimi-code/models.html)明确建议切换模型或思考强度时开新会话，因为原有上下文缓存会失效。优化目标不是强求 100% 命中，而是**让无法避免的冷启动只面对小上下文，并消除可避免的工具/配置/模型变动**。

### 1.5 工具结果把大块内容永久留在后续历史里

主会话工具结果累计 248 万字符，其中超过 8,000 字符的大块有 79 块，最大单块 8.36 万字符。开发子代理曾单次 `Read` PRD 返回 3.96 万字符，这段内容会驻留并在后续 75 步反复作为历史发送。即使缓存命中，也持续扩大上下文；一旦缓存失效，就变成大额 freshIn。

`.gitignore` 只影响 Grep/Glob 等搜索枚举，不能阻止 `Read` 直接读取文件。巨型 HTML 母版最大可达 100 万字节，`wire.jsonl` 也不应被通读。正确方式是：先查大小和结构，按需读取区间；重复统计写本地脚本；由已生效的 PreToolUse 输入守卫拦截无分页大文件读取，模型只保留必要片段。

### 1.6 协作与质量问题都有具体证据

1. **并行前的隐含决策冲突**。底座与表单同时起跑，出现 `work_item.id` 一边按整型、一边按 UUID，以及 `/daily` 前缀重复挂载。集成时已修复并推送 `integration/pm-001` 的 `d77c726`，232 个测试全过。这印证 Cognition 所说的「动作携带隐含决策」：并行不是天然错误，未冻结公共决定就并行才会制造返工。
2. **未自测脚本流入下一阶段**。测试左移时发现前序脚本把中文字符直接写进 bytes 字面量，导致 `SyntaxError`，连运行都做不到。开发门必须先过 `py_compile`/编译和单元测试，不能把语法错误交给 QA 发现。
3. **空骨架造成假绿风险**。AC-D01～D34 共 34 条，早期只有 4 条真断言，30 条是骨架。如果只检查 pytest 退出码，未实现的验收也会被放行。AC 必须逐条有真实业务断言，不能只 `assert 200`，未做项只有 R0 批准豁免才可保留。
4. **母版保护有效，校验脚本本身也要被校验**。两份 HTML 母版 SHA256 rolling `b8d04d85…`、full `3d887ad6…` 在多仓一致，篡改 1 字节的负向控制正确报 FAIL。QA 的 `--allow-sup-patch` 正则曾误报残留 `+''`，实际母版没有漂移；PRD §9.2 示例曾漏写 `</td>`，开发已按真实母版锚点打可逆补丁。结论是不能因工具误报就放宽字节级保护，也不能让文档示例替代真实锚点。
5. **干净实例会失忆重踩坑**。N100 Python 3.14 缺 `ensurepip`，需要以 `venv --without-pip` 引导 pip；PM-003 与 PM-005 两个独立干净实例各自踩了一次，各花十几步。新实例省 token 但会丢踩坑记忆，必须用 NOTES.md 把环境坑点和已拍板决定带过去。
6. **外部推送授权不能转述**。Auto Review 对向远程私有仓分支 `git push` 要求用户本人在普通文本对话中明确授权；弹窗按钮形成的系统通知 JSON、父代理转述都可能不被认定为直接授权。拒绝后不得重试或换路径绕过。
7. **模型生命周期和配额倍率已变化**。官方模型页把 `k3`、`k3-256k` 标为 `retiring soon`，K2.8 将于 2027-01-12 退役；`k3`（1M）配额消耗约为 `k3-256k`（256K）的 2 倍，而本次开发子代理峰值不到 18.7 万，未用满 256K。Highspeed 只加快模型输出，不加快工具与脚本，却消耗约 2～6 倍配额，当前任务形态不应使用。

---

## 第 2 章 业界五大主流流派调研与取舍

### 2.1 多智能体并行编排派：保留独立上下文，拒绝无边界扩张

Anthropic 在《[Building effective agents](https://www.anthropic.com/research/building-effective-agents)》强调优先选择能满足任务的最简单结构，在《[How we built our multi-agent research system](https://www.anthropic.com/engineering/multi-agent-research-system)》给出 orchestrator-worker 实践：子代理拥有独立上下文，探索后只回传约 1,000～2,000 tokens 的精炼结论；代码协作可用 git worktree 隔离写入。

其代价也有官方实测：单 Agent 通常约为聊天的 **4×** token，多智能体约为 **15×**；内部 BrowseComp 分析中，token 投入本身解释约 **80%** 的效果方差。多智能体有效的一部分原因就是投入更多推理资源，并非免费午餐。

**本方案取舍**：对边界清晰、可独立交付的模块继续并行，因为它已被四个开发子代理验证；每个子代理只返回 commit、测试摘要、风险和交接指针。底座、公共入口、字段类型等强耦合工作先单线完成，不把「多开几个 Agent」当默认答案。

### 2.2 单主线共享上下文派：吸收隐含决策原则，不退回纯单线程

Cognition/Devin《[Don't Build Multi-Agents](https://cognition.ai/blog/dont-build-multi-agents)》提出两条原则：共享完整推理轨迹而非只传消息摘要；动作携带隐含决策，冲突的隐含决策会产生坏结果。其推荐默认单线程线性代理，超长任务再做专门历史压缩。

完全只传一句摘要确实会丢关键理由，但把完整轨迹复制给所有代理又会重建上下文膨胀。纯单线还会延长大项目周期，并可能形成一个同样膨胀的主会话。

**本方案取舍**：把「共享完整轨迹」落实为共享可追溯的**决策事实源**——PRD、ADR、接口契约、微契约卡、Delta 卡与 NOTES，而非复制全部聊天。底座/强耦合决策单线先行，解耦模块再并行；微契约卡同时记录决定与理由，让并行代理不各自猜测。

### 2.3 Spec 驱动契约锚点派：只取轻量 Delta，不引入重型仪式

GitHub Spec Kit 采用 `/specify → /plan → /tasks → implement`，OpenSpec 采用 `Propose → Apply → Archive`，以 ADDED/MODIFIED/REMOVED 增量 delta 合并主 Spec。对比见 [Spec Kit vs OpenSpec](https://intent-driven.dev/knowledge/spec-kit-vs-openspec/)。

本方案不安装新的重型框架，不复制 BMAD/Spec Kit 式几十份长 Markdown，也不另建一套与现有 PRD、契约、滴答卡竞争的事实源。只吸收 OpenSpec 的三个动作：

- **Propose**：唯一主事实源保持不动，变更先写成 1 页 Delta 卡，精确引用原文块；
- **Apply**：开发和测试只读 Delta 卡及主文档受影响片段，按不超过 10 条可勾选 tasks 执行；
- **Archive**：验收后一次性合并主 Spec，清理废止交叉引用，Delta 卡保留归档指针。

这解决大 PRD、公共规范「每次都全文重写、改不动、读不完」的问题，也保留现有 CR 编号与 R0 批准门禁。

### 2.4 上下文与 KV-Cache 工程派：小上下文、外部记忆、稳定前缀

Anthropic《[Effective context engineering for AI agents](https://www.anthropic.com/engineering/effective-context-engineering-for-ai-agents)》指出 Context Rot：上下文变长后，注意力被稀释，既增加费用也降低检索与推理质量；应保留最小但高信号的信息集合，用文件系统和按需读取承载长期记忆，并以 compaction、结构化 NOTES、独立子代理处理长任务。

Manus《[Context Engineering Lessons](https://manus.im/blog/Context-Engineering-for-AI-Agents-Lessons-from-Building-Manus)》补充了可执行经验：

- **围绕 KV-Cache 设计**：稳定前缀、追加式上下文，不在开头写动态时间；
- **Mask Don't Remove**：工具定义在前，运行中装卸工具会使缓存失效，与本次 `tools_snapshot` 后 53.69 万失配互相印证；
- **文件系统作为终极上下文**：大结果落盘，按需取片段；
- **Recitation**：在长任务末尾刷新简短目标卡，避免跑题；
- **Keep the Wrong Stuff In**：保留错误与踩坑记录，避免模型重复尝试已失败路径。

自动压缩不能替代主动交棒。当前 `compaction_trigger_ratio=0.75`，合法配置范围为 0.5～0.99；1M 模型下约 78.6 万才触发，等它保护一个开发子代理已经太晚。因此本方案把 **15 万 tokens 或 80 步**设为主动交棒线，主会话则定期手动 `/compact`，并在压缩前把决定写入控制文档或 NOTES。

### 2.5 机器可执行验收与脚本批处理派：让退出码和基线对照防放水

SWE-bench 的 **F2P（Fail-to-Pass）/P2P（Pass-to-Pass）**提供了清晰标准：新增测试在未修复基线上必须失败，在新代码上必须通过；既有测试必须继续通过。ImpossibleBench 等研究对弱测试、主观评判和智能体投机提出警示，所以「AI 说测过」「HTTP 200」「空断言全绿」都不能作为验收依据。

Anthropic《[Introducing advanced tool use](https://www.anthropic.com/research/advanced-tool-use)》中的 Programmatic Tool Calling/Code Execution 给出另一条优化路径：把循环、条件、过滤和汇总写进脚本，中间数据只在脚本内流动，模型只看最终表格。其公开复杂研究示例输入 token 从 43,588 降到 27,297，约省 37%；其他特定 Code Mode 案例可见约 98% 节省，但不能当作普遍承诺。[Sysvoy 对公开资料的汇总](https://sysvoy.com/insights/programmatic-tool-calling-agent-costs/)给出多工具生产流通常约 20%～40% 的输入节省，也指出单调用流程可能反而更贵。

**本方案取舍**：重复约 5 次以上的 curl、MCP 查询或数据整理，优先写脚本或 batch 一次执行；原始结果留文件，对话只回汇总。测试执行本身用 pytest/shell，不消耗模型 token；模型只负责编写、审阅和归因。

---

## 第 3 章 定稿后的目标工作流与具体解决思路

### 3.1 环境分工：Mac 完成全部验证，N100 只接正式版

R0 最新拍板的环境边界如下：

| 环境 | 用途 | 硬边界 |
| --- | --- | --- |
| Mac `/Users/daluo/data/code-work/` | 需求分析、PRD、开发、自测、R5 独立验收、R0 人工 UAT | 所有日常编码与测试在这里闭环；不依赖聊天记忆找版本 |
| Mac L2 colima | 本地 Docker 与一次性 PostgreSQL 集成测试 | 服务只绑 `127.0.0.1`，使用独立 `_test` 库或一次性容器 |
| N100 正式服务器 | R0 批准后的正式版运行 | 只有本地 UAT 通过且 R0 明确确认正式版后才执行 `deploy.sh` |
| 旧 `/Users/daluo/data/code/metaweave` | 既有小文件基准 | 新工作不在此扩写或搬迁，统一使用新工作区 |

本机 L2 已就绪：colima 0.10.3，vz/arm64，2 CPU、4GB 内存、60GB 磁盘；docker CLI 29.10.2，Compose v5.8.1，未安装收费的 Docker Desktop。`postgres:16-alpine` 已拉取并打好本地短名 tag，以规避 DNS 污染；新镜像使用 `docker.m.daocloud.io/library/` 前缀。不用时 `colima stop` 释放约 4GB 内存，`colima start` 约 10 秒恢复。

集成测试优先 `docker run --rm` 启动一次性 PG，测完自动销毁，零残留。Mac 是 arm64，N100 是 x86_64：Python 依赖在目标机安装；Go 使用 `GOOS=linux GOARCH=amd64` 交叉编译；多架构 Docker 镜像用 buildx 或在目标机构建，不能把本机 arm64 产物直接当 amd64 正式包。

### 3.2 端到端流程图

门 0 是立项前置门，门 1～4 是四道交付质量门：

```text
R0 提出目标/优先级
        │
        ▼
[门0 立项与契约先行]  R1(k3.1-pro) + R2
精炼 PRD/AC 或 Delta → R0 确认 → 底座单线实现或冻结微契约卡
        │ 输入：目标、现状、受影响文档
        │ 输出：唯一事实源 + AC + 微契约 + 模块边界
        ▼
[门1 开发自测]  R3/R4(k3)，解耦模块可并行，各自 worktree
编译/py_compile + 单元测试全绿 + NOTES 更新 + commit/push
        │ 不过：开发自己修，不流入 QA
        ▼
[门2 R5 本地独立验收]  独立 -qa 工作区，只写 tests/
Flash 干净实例：现成脚本 + 常规批量 AC 测试
        │ 接力，不跨阶段 resume
Pro 干净实例：diff/AC 审查 + 边界/越权/事务 + 失败归因
        │
        ├─ F2P：新测试在基线失败、在新代码通过
        ├─ P2P：老测试全过，不删/不松老断言
        ├─ AC 0 空骨架 + 负向控制抽查 + 退出码证据
        └─ 打回最多 2 轮；第 3 轮或连锁问题熔断报 R0
        ▼
[门3 本地 UAT]  R6 起本地服务/一次性 PG，R0 亲手试用
127.0.0.1 网址 + 测试账号 + 可勾选 TC 卡
        │ 发现问题：回门1/门2；AI 不代勾主任务
        │ R0 明确批准正式版
        ▼
[门4 正式部署]  R6 执行 deploy.sh <commit或tag>
连通/磁盘 → pg_dump 非空备份 → amd64 构建 → 向前兼容迁移
→ 更新服务 → 只读健康冒烟 → 必要时仅应用一键回滚
        │
        ▼
R0 正式环境复核，亲手勾主任务；T-005 跟踪部署能力落地
```

### 3.3 门 0：立项与契约先行

**负责人与模型**：R1 用 `k3.1-pro(high)` 做需求分析、精炼 PRD 和 AC；R2 用同一重决策池做契约与重大冲突裁决，日常集成执行使用 `k3(high)`。R1、R2 各自在跑子代理最多 2 个，不再共享单并发名额。

**输入**：R0 目标、现有 PRD/契约/原型、真实约束。小改使用 Delta 卡，新功能使用精炼 PRD，不把旧长文全部塞进每个子代理。

**必须输出**：

1. 已确认 PRD/AC 或 Delta 卡，待确认问题清零；
2. 模块边界和依赖关系；
3. 对底座/公共层，先单线实现，或先冻结《模块接口微契约卡》；
4. 派单 prompt 内嵌不超过 2KB 微卡，并只附受影响文档片段。

微契约至少明确：字段精确类型与枚举、URL 前缀只在外层挂载一次（内部不再带 `/daily`）、`ctx` 精确签名、迁移号段、公共入口 owner、已拍板的隐含决策。没有这张卡，不并行派强耦合模块。

**硬门禁**：R0 未确认业务规则不冻结；公共类型、路由前缀和迁移号段未定不并行；需求模糊项不得由开发或 R5 自行拍板。

### 3.4 门 1：开发自测后才提测

R3/R4 使用 `k3(high)`，在 Mac 各自 feat 分支和独立 worktree 开发。开工先读 PRD/Delta、微契约、NOTES 和交接文件，只读取相关片段。

提交前依次完成：

1. Python 全量相关文件 `py_compile`，或 Go/前端对应编译、类型检查；
2. 单元测试覆盖正常、边界、非法、无权限、重复提交与冲突，期望值来自 PRD/契约/手算；
3. 老测试不删、不注释、不放宽；
4. 本地集成需要真实库时，用 colima 一次性 PG；
5. 把环境坑点、失败尝试和决定写入 NOTES.md（不超过 2KB）；
6. 真实命令退出码为 0，工作区无遗漏，才 commit/push 并提测。

**硬门禁**：语法错误、编译错误、未跑测试、测试摘要造假、带未消化 CR 均不得进入 R5。QA 不再承担「帮开发第一次运行代码」的职责。

### 3.5 门 2：R5 本地独立验收

R5 的独立性包括四层：**异厂模型、干净黑盒上下文、只测不改业务代码、退出码证据**。开发解释可以作为线索，不能作为放行证明。

R5 在目录名以 `-qa` 结尾的独立 QA 工作区工作，自动启用本机 `gov_hooks.py qa-guard`；Edit/Write 只允许 `tests/`，pre-commit 再做一道范围检查。Bash 仍需权限审批，因为钩子不是完整安全沙箱。

两段接力各自新开干净实例：

| 阶段 | 模型 | 工作 | 输出 |
| --- | --- | --- | --- |
| Flash 批量执行 | `OpenCode Go/deepseek-v4.1-flash(low)` | 跑现成脚本、补常规批量测试，用例名和断言带 AC 编号 | 机器结果、失败清单、常规 AC 覆盖表 |
| Pro 核心复核 | `OpenCode Go/deepseek-v4-pro(high)` | 读 diff 与相关 AC，做边界、越权、事务、失败归因复核 | 独立结论、风险、放行/打回证据 |

R5 岗位在跑子代理最多 2 个；Flash/Pro、左移/正式验收各自使用干净实例，不跨阶段 resume。OpenCode 池限流时暂停新派，已有实例跑完自然收敛。

放行还必须同时满足：

- **F2P**：新增测试 checkout 到基线 commit 跑一次，确认因目标缺陷失败；再对新代码运行并通过。基线若因环境或无关错误失败，不算有效 F2P。
- **P2P**：原有测试全过；diff 不得删除或放宽老断言，合理修改须 R2 批准并说明行为变化。
- **负向控制**：对字节校验、权限、关键解析器等抽查篡改 1 处，工具必须报错，防止测试工具永远返回成功。
- **AC 0 空骨架**：每条 AC 有真实业务断言，禁止只 assert 200、空 `pass` 或无意义快照。未做项必须 R0 批准豁免并留记录。
- **证据精简**：核心校验只看 JSON、断言汇总和退出码；视觉只抽查关键 1～2 张截图，在短会话看完即弃，不把大图长驻主会话。

业务 bug 打回开发修，**最多打回 2 轮**；第 3 轮仍不过或出现连锁新问题，立即熔断，以三件套报 R0。需求模糊项挂「需求待拍板」，R0 拍板并补 Delta 后再测，R5 不自造验收口径。

### 3.6 门 3：R0 本地人工 UAT

前置自动化测试与 R5 独立验收全部通过后，主控无需 R0 提醒，立即按公共规范 4.5 创建/更新独立 UAT 用例勾选卡；卡片字段、账号分角色、TC 步骤与精确通过标准以该节为唯一详述处。R6 或本地执行岗位启动绑定 `127.0.0.1` 的服务和独立测试库，交付本地网址、账号与版本 commit，真实密码只放受控清单。

R0 按真实业务路径亲手试用，发现问题回本地门 1/门 2 修复复验。主控只读勾选状态辅助跟进，不代 R0 认定通过；未经 R0 批准不进入门 4、不升级正式环境。

### 3.7 门 4：`deploy.sh` 参数化部署 N100 正式版

统一入口：

```bash
./deploy.sh <commit或tag>
```

版本号是参数，不依赖某个长会话记得「刚才部署的是哪版」。干净会话或直接登录服务器都应能按 Runbook 执行。脚本顺序固定：

1. 检查 SSH 连通、目标架构、磁盘和当前版本；
2. `pg_dump` 备份正式库，验证文件存在、非空且大小合理，记录路径；
3. 构建 linux/amd64 部署包并校验制品；
4. 执行向前兼容数据库迁移，失败立即停止，不继续更新服务；
5. 更新正式应用服务；
6. 运行只读健康、登录和核心流程冒烟；
7. 应用异常时按版本一键回滚应用代码；数据库异常停止并报警，**绝不自动覆盖回滚数据库**；
8. 输出版本、备份、迁移、冒烟与回滚信息，提醒 R0 复核后亲手勾主任务。

历史存量 T-001 已搭好的 N100 隔离 UAT（18090）是一次性衔接例外，按 R0 安排走完后回收隧道和临时容器，不代表恢复 N100 日常 UAT。deploy.sh 编写、回滚演练和存量收尾由 T-005 跟踪。

### 3.8 增量 Delta 变更管理

适用于 PRD 小改、CR 和公共规范修订，模板见[《契约微卡与增量 Delta 模板》](../07-模板/契约微卡与增量Delta模板.md)。一张 Delta 卡包含：

| 字段 | 要求 |
| --- | --- |
| 变更 ID 与原因 | 沿用 CR 编号或规范变更号；原因不超过 3 行 |
| ADDED / MODIFIED / REMOVED | 精确引用主文档稳定章节号或标题及原文块，写清新旧内容 |
| 受影响文件 | 列全 PRD、契约、代码、测试、模板与岗位卡，不夹带无关文件 |
| Tasks | 不超过 10 条可勾选项，含自测、F2P/P2P 和文档同步 |
| 归档检查 | 验收后合并主 Spec，清理废止引用，记录主文档 commit |

执行期只读「Delta 卡 + 主文档受影响片段」。归档后主文档重新成为唯一事实源，Delta 只留历史与归档指针，不允许主文档和 Delta 长期各说一套。

---

## 第 4 章 模型分工、思考强度与额度并发策略

### 4.1 当前五个池模型与主会话

配置位于 `~/.kimi-code/config.toml` 的 `[secondary_model]`、`[secondary_model.models]`；`default_model` 为 R0 主会话模型。当前岗位池如下：

| 池模型 | 思考强度 | 用途 | 并发纪律 |
| --- | --- | --- | --- |
| `kimi-code/k3.2-flash` | low（主会话按 default_model） | 轻量排版、文案微调、简单小修改；R0 主会话 | 不承担产品定稿或复杂独立验收 |
| `kimi-code/k3` | high | R3/R4 开发，R2 日常盘点/初审/集成，R6 环境与部署脚本 | 每岗位在跑子代理 ≤2 |
| `kimi-code/k3.1-pro` | high | R1 产品/PRD/Delta 定稿，R2 重大架构/契约/冲突 | R1、R2 各自 ≤2，不共享单并发 |
| `OpenCode Go/deepseek-v4.1-flash` | low | R5 现成脚本与常规批量测试 | R5 岗位合计 ≤2，干净实例 |
| `OpenCode Go/deepseek-v4-pro` | high | R5 核心挑刺、边界/越权/事务与独立复核 | R5 岗位合计 ≤2，干净实例 |

**R1～R6 每岗位在跑子代理各自最多 2 个，不设全局总人数上限。**主控派单前核对各岗位活动任务，超额排队。某模型池出现 429/限流或 OpenCode `rolling.status!=ok` 时，只暂停向该池新派并排队回血，已有实例跑完自然收敛；不能用多开窗口规避，也不为压全局总数打断健康实例。

规则定稿后 **冻结至少 1 周**，除官方退役/改价、连续返工或限流等紧急例外，不在会话中途改 rule、模型或 effort。切换只改配置池条目和静态岗位说明，业务规则不随模型漂移。

### 4.2 K3 生命周期与候选模型 A/B

短期保持现有池稳定，禁止 Highspeed 和 `-fast` 变体。`k3-256k` 的配额约为 `k3` 一半，`k3.2-flash(high)` 是日常开发接替候选，但两者都不能仅凭价格或官方介绍直接替换，应先做小样本 A/B：

1. 选 1 个边界清晰、具有代表性的模块，固定同一 PRD、微契约卡和测试口径；
2. 分别用当前模型与候选模型启动干净新实例，独立 worktree，不共享实现答案；
3. 比较单测一次通过率、R5 返工轮次、最大上下文、cacheIn/freshIn、5h 窗口百分比、PRD 偏离度与交付时长；
4. R0 确认质量不降、综合消耗更优后才切换；样本不足时保持现状，不夸大一次结果；
5. 切换只改 config 池条目与岗位模型名，不重写流程规则。

`k3-256k` 也已标注即将退役，因此它是节省配额的短期候选，不是长期稳定承诺。模型可用性以官方页面和 Console 实际服务模型为准。

### 4.3 OpenCode 调度与零 token 测试

OpenCode 按月订阅，可在 R0 看到更合适、更便宜模型后调整，只改池配置并遵循同类 A/B。DSH 按 R0 决定保持原样。每次派 OpenCode 前必须查 `/v1/usage`，确认 `rolling.status=ok`；达到 rate-limited 或 rolling 未恢复时排队，不硬撞。

测试执行与模型判断解耦：pytest、shell、编译和统计脚本本地运行是 0 模型 token。额度不足时仍可跑现成测试、整理机器结果，把需要语义判断的 diff 审查留到窗口恢复后的干净 Pro 实例。

### 4.4 子代理交棒纪律

满足任一条件就交棒：上下文接近 **15 万 tokens**，或接近 **80 步**。先 commit 可运行现场，更新 NOTES/交接文件，写明目标、当前 commit、已做、未做、失败尝试、下一步和验证命令，再开干净实例。

久置几十分钟到几小时的老实例不 resume 长历史，因为缓存 TTL 过期会整段重算；改为读交接和 NOTES 开新实例。resume 只用于同一任务刚断线、短时间续修，且不传 `model` 或 `subagent_type`，严禁跨开发/验收/文档大阶段连环 resume。

---

## 第 5 章 KV-Cache 缓存命中率与工具层硬护栏

### 5.1 提高命中率的五招

1. **压小冷启动基数**。主控不堆长文和原始日志，子代理 15 万/80 步交棒，大输入按需 Grep/分页。即使 TTL 到期，也只重算小上下文。
2. **久置带 NOTES 开新实例**。不要为了「保住缓存」resume 数小时前的 40 万上下文；交接文件比整段历史更便宜、更清晰。
3. **会话中不换模型、effort 和工具列表**。工具在会话开始一次载齐，配置集中修改；OpenCode 的 `x-opencode-session` 在同会话保持稳定，不中途换 provider。
4. **静态文档和配置保持稳定**。AGENTS.md 不写当前日期、动态进度和任务状态；rule 冻结至少 1 周，避免每次对话都改变前缀。
5. **Prompt 固定模板放前、参数放后**。岗位、输出格式和边界保持稳定，任务号、路径、commit 等变量放尾部，尽可能保留公共前缀缓存。

在 97.30% 基线下，继续追求平均值的边际收益很小；12 次异常失配贡献约 70% freshIn，才是主要治理对象。**不做定时发空消息保活缓存**：空消息本身产生调用与输出，且不能替代缩小上下文，是亏本做法。

### 5.2 从 PostToolUse 截断到 PreToolUse 输入守卫（真实演进案例）

最初方案准备用 `~/.kimi-code/hooks/context_offload.py` 挂载 `PostToolUse`，对超过 12,000 字符的工具结果保留首尾并落盘全文。实测制造原始 **16,000 字符**输出后，平台传给 `PostToolUse` 钩子的 `tool_output` 却只有 **2,000 字符预览**。钩子拿不到完整原文，就无法可靠保留 pytest 尾部报错或把全文落盘，因此放弃 PostToolUse 截断方案；现网没有注册该钩子，不能把设计稿当已生效能力。

现网已上线 `~/.kimi-code/hooks/input_guard.py`，注册为 `event="PreToolUse"`、`matcher="Read|Bash"`，在污染上下文前拦截：

- `Read` 读取 >80KB 文件且未传 `n_lines`，或 `n_lines`>400：拦截并提示 Grep/按行号分页，建议每次 ≤200 行；
- Bash 无管道裸 `cat` 大 `.html/.log/.jsonl`：拦截并提示 `tail -n 50` 或 Grep；
- 真实会话验证：107KB 文件无分页 Read 被拦，传 `n_lines=3` 正常放行。

这次演进说明钩子规则必须以真实输入契约和端到端实测为准。需要中间内容时按 Grep 命中与行号区间补读，不重新通读整份文件。[官方 Hooks 文档](https://www.kimi.com/code/docs/en/kimi-code-cli/customization/hooks.html)说明异常、超时和非约定错误退出默认放行，即 fail-open；输入守卫只承担减少大输入，安全仍由 permission.rules、`gov_hooks.py`、提交前 pre-commit 检查、分支保护和 R0 人工拍板共同承担。

### 5.3 复用现有治理钩子和权限

| 防线 | 作用 | 边界 |
| --- | --- | --- |
| `gov_hooks.py precompact` | PreCompact 自动备份会话与控制文档，保留最近 20 份；已扩至 `docs/prd`、`docs/00-治理` 一层 `*.md`（各最多 30 个） | 备份含敏感上下文，目录 700、文件 600，不入 git |
| `gov_hooks.py baseline-guard` | Stop 时提醒需求/范围/计划/决策基准落盘 | 提醒后由岗位核实，不重复改写 |
| `protect-contract` | 白名单已收紧为 `("develop",)`；main、detached HEAD 改契约/AGENTS 被拦，MERGE_HEAD 冲突态放行 | 复杂 Bash 只能启发式检查，仍需提交前检查 |
| `qa-guard` | 仅目录 basename 以 `-qa` 结尾且根 AGENTS.md 前 4KB 含 `GOV-AI-001` 时，限制 Edit/Write 只写 `tests/` | 两条件缺一不可；R5 开工自检，Bash 不受完整约束 |
| `dida-guard` + permission deny | 拦截 complete/delete 滴答任务 | 主任务只能 R0 亲手完成 |
| `input_guard.py` | PreToolUse 拦截未分页大 Read 与裸 cat 大日志 | 已实测放行小分页；fail-open 不作安全边界 |

`gov_hooks.py` 上述 P0 修复与 precompact 扩展已由原 R6 自测 **14/14 通过**，修复前备份为 `gov_hooks.py.bak-20261231-062907`。本机真实 `config.toml` 共注册 6 段：precompact、baseline-guard、protect-contract、qa-guard、dida-guard、input_guard。

主会话定期手动 `/compact`，它保留会话与定时器，优于 `/new` 丢失定时器；压缩前先落盘基准和 NOTES。周期性空转巡检 cron 应关闭或取消，改为子代理完成通知、额度恢复等必要单次提醒，以事件驱动代替无产出轮询。

---

## 第 6 章 定期分析复盘机制

### 6.1 三档节奏与紧急例外

| 节奏 | 触发条件 | 做什么 | 是否改规则 |
| --- | --- | --- | --- |
| 实时脚本告警 | 子代理上下文 >15 万或 >80 步；OpenCode rolling ≥80%/429；主会话平均上下文 >20 万 | 本地 Python 解析 wire.jsonl 与 `/v1/usage`，提醒交棒、停派或压缩 | 只止损，不改规则 |
| 有活日报 | 当天实际跑过子代理 | 本地脚本约 1 秒出表，主控附不超过 100 字结论 | 不改规则；无活不出空日报 |
| 周度/里程碑复盘 | 固定每周 1 次，如周日晚；或大需求完整走完 | 汇总样本，由 `k3` 或主控形成 1 页调整提案，R0 拍板 | 拍板后集中改一次，再冻结 ≥1 周 |
| 紧急例外 | 同类任务连续 2 次返工、撞 5h/429、官方模型退役/改价 | 先止血和保留证据，再提交例外调整 | R0 批准后修改并记录原因 |

日报固定字段：调用数、freshIn/cacheIn/output、平均上下文、最大上下文、缓存命中率、429/失败次数、交付任务数。原始解析、表格和阈值判断全部由本地脚本完成，不消耗模型 token；模型只看汇总，不逐行读 wire。

### 6.2 三层统计口径必须分开

1. **总吞吐 token（含 cacheIn）**：观察请求规模、窗口压力和长历史重发，不直接等同现金费用。
2. **freshIn 新输入**：观察缓存效率、TTL 冷启动和模型/工具切换代价。
3. **官方额度百分比**：Kimi 以 Console `/usage` 等官方展示为准，OpenCode 以 `/v1/usage` 为准。窗口积分算法不透明时不自行换算；OpenCode 美元成本不等于 5h 余量。

周报同时看质量：一次通过率、返工轮次、漏测与需求偏离，防止为了省 token 把上下文压到无法正确交付。

---

## 第 7 章 安全、Auto Review 外部发布与交接纪律

### 7.1 数据、邮箱、数据库与容器

- 授权码、密码、真实 Word 样本和业务数据不入 git。参考材料放仓库外 600/700 受控目录，仓库测试使用合成 fixture。
- IMAP 只用 `BODY.PEEK` 只读，避免改变已读状态；SMTP 默认 dry-run，不向真实地址发测试信。
- 测试库必须 `_test` 后缀，用完 DROP；绝不碰 5432 演示/正式库。N100 不再是日常开发测试场地。
- 本地一次性容器使用 `--rm`，遗留测试容器经确认后 `docker rm -fv` 清理；容器 root 写文件后先 chown，再让宿主 Git 操作。
- 服务绑定 `127.0.0.1` 与独立测试库；正式部署只经批准后的脚本入口。

### 7.2 推送和外部发布审批

Auto Review 下，`git push` 到远程 `develop/main`，尤其私有仓，必须由 R0 在**普通对话文本**中明确授权，写清仓库、分支、目录或提交范围。按钮弹窗产生的系统通知 JSON、父代理转述可能不被认可；一次拒绝后禁止重试、改命令或换路径绕过。

底层命令审批由 AI、安全钩子和权限系统把关；PRD、契约、合并、UAT、发版等业务拍板走三件套：`⏳` 短消息 + 按钮 + 滴答【待你拍板】卡标题。技术可执行不等于业务已批准。

### 7.3 交接最小包

每次跨实例交接只传：任务编号与目标、当前分支/commit、微契约或 Delta 指针、NOTES、测试命令与最近退出码、未决问题、下一步。不要把整段聊天、所有工具输出和多份长 PRD 再复制一遍。外部推送授权、R0 UAT 结论等人工决定必须引用原始任务记录，不能凭父代理记忆伪造。

---

## 第 8 章 落地清单、验收核对与后续路线图

### 8.1 已落地生效项

| 项目 | 核对方法 | 通过标准 |
| --- | --- | --- |
| 五模型池、default_model 与 rule | 查看 `~/.kimi-code/config.toml` 的 `default_model`、`[secondary_model.models]` | 岗位模型与第 4 章一致，主会话为 `k3.2-flash` |
| 临时故障重试上限 | 查 `[loop_control].max_attempts_per_step` | 值为 3；未被解释为开发总步数限制 |
| 自动压缩参数 | 查 `compaction_trigger_ratio` | 当前 0.75；主动交棒不等待自动压缩 |
| 前置输入守卫 | 查 `input_guard.py` 的 PreToolUse 注册；无分页 Read >80KB 文件，再以 `n_lines=3` 读取 | 大文件无分页被拦，小分页放行；真实 107KB 用例已验证 |
| 现有权限与 gov_hooks | 查 permission.rules、6 段 hook 注册、`qa-guard` 两条件及 `protect-contract` 白名单 | complete/delete 被拒；main/detached HEAD 被拦；P0 修复自测 14/14 通过 |
| Mac L2 环境 | `colima status`、`docker compose version`、`docker image inspect postgres:16-alpine` | colima 正常运行，Compose 可用，PG 本地短名存在 |
| 统一工作区 | `ls /Users/daluo/data/code-work/` | 新开发测试均在 code-work 下 |

### 8.2 随 v0.5.0 同步进规范的流程制度项

- Mac 本地需求—开发—R5—UAT 闭环，R0 批准后才部署 N100 正式版；T-001 存量 UAT 仅作一次性衔接。
- 底座/公共层微契约先行，并行模块内嵌 2KB 微卡；公共入口和迁移号段先分配。
- NOTES.md 踩坑本、15 万/80 步交棒、久置不 resume。
- Delta 卡 Propose/Apply/Archive，验收后合并主事实源。
- R5 `-qa` 隔离、Flash/Pro 干净实例、F2P/P2P、AC 0 空骨架、负向控制、最多打回 2 轮。
- 缓存亲和五原则、禁 Highspeed/`-fast`、三档复盘、规则冻结 1 周、模型 A/B 后切换。
- Auto Review 普通文本 push 授权，拒绝后不重试不绕过。

核对方式：检查 GOV-AI-001 v0.5.0 对应章节、[契约微卡与增量 Delta 模板](../07-模板/契约微卡与增量Delta模板.md)、两仓 AGENTS.md 与 6 张岗位卡；运行公开仓 `make link-check`，两仓对变更 Markdown 做相对链接检查。持久 pre-commit 未获安装授权时，直接运行已核验检查脚本并核对退出码 0。

### 8.3 待后续小步验证项

| 后续项 | 小步验证与退出标准 |
| --- | --- |
| 开发模型 A/B | 同 PRD/微契约干净实例对照；质量不降且消耗更优，经 R0 批准才改池 |
| `deploy.sh` 编写 | 用非正式目标演练参数化版本、非空备份、迁移失败停手、只读冒烟 |
| 回滚演练 | 验证应用可回到上一版本；数据库异常只停手报警，不自动覆盖恢复 |
| NOTES 首次建文件 | 各项目用模板建立 ≤2KB NOTES，下一次干净实例能避免一个已知坑即算有效 |
| 实时统计脚本 | 用历史 wire 样本核对三种统计口径和阈值，只告警不自动改规则 |
| T-001/T-005 收尾 | 存量 N100 UAT 走完回收临时资源；部署与回滚能力纳入 T-005 验收 |
| 持久 `.git/hooks/pre-commit` 安装 | **待 R0 直接授权**；未授权前不写 `.git/hooks`、不改持久 hooks 配置、不用 `--no-verify`，提交前直接运行检查脚本并核对退出码 0 |

本方案的验收不以「文档已写」为终点，而以三类 observable 结果为准：主会话平均上下文下降且异常 freshIn 可追溯；新需求不再出现公共类型/路由未冻结就并行；每个交付都有本地自测、独立 F2P/P2P 和 R0 UAT 证据，正式部署可重复、可备份、可安全停止。

---

## 主要资料来源

- Kimi Code：[Membership](https://www.kimi.com/code/docs/en/kimi-code/membership.html)、[Models](https://www.kimi.com/code/docs/en/kimi-code/models.html)、[Hooks](https://www.kimi.com/code/docs/en/kimi-code-cli/customization/hooks.html)。
- Anthropic：[Building effective agents](https://www.anthropic.com/research/building-effective-agents)、[Multi-agent research system](https://www.anthropic.com/engineering/multi-agent-research-system)、[Effective context engineering](https://www.anthropic.com/engineering/effective-context-engineering-for-ai-agents)、[Advanced tool use](https://www.anthropic.com/research/advanced-tool-use)。
- Cognition：[Don't Build Multi-Agents](https://cognition.ai/blog/dont-build-multi-agents)。
- Manus：[Context Engineering for AI Agents](https://manus.im/blog/Context-Engineering-for-AI-Agents-Lessons-from-Building-Manus)。
- Spec 驱动与程序化工具：[Spec Kit vs OpenSpec](https://intent-driven.dev/knowledge/spec-kit-vs-openspec/)、[Sysvoy Programmatic Tool Calling 分析](https://sysvoy.com/insights/programmatic-tool-calling-agent-costs/)。

> 第 1 章的项目数据来自本次 wire.jsonl、OpenCode CSV、集成提交与测试记录；外部厂商数字均按上述公开资料引用。不同统计筛选范围已分别注明，不用推算值冒充满官方余量。
