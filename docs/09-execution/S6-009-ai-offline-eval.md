# S6-009：AI 动作离线评测

> 类型：AI 运营/质量　版本：v0.1.0　状态：已完成　创建日期：2026-12-13
> 风险级别：R1（只读模型调用，不写业务数据）
> 关联需求：AI-001
> 关联：[S6-001](S6-001-ai-gateway.md)、[ADR-029](../02-architecture/adr/ADR-029-ai-gateway-and-controlled-actions.md)、[AI 架构](../02-architecture/ai-architecture.md)

## 1. 目标

为 AI 动作提供可重复、可版本化、机器可判定的离线评测：固定输入与断言，直接调用模型网关，输出 JSON 报告；不连接数据库、不写业务数据，也不替代在线监控。

## 2. 实现

- 评测包：`internal/app/ai/eval/eval.go`
  - `Suite`：名称、逻辑能力、数据等级、系统提示、用例列表；
  - `Case`：`input`、可选 `system`、`expectJson`、`contains`、`notContains`、`jsonKeys`；
  - `Run`：校验套件（名称/能力/非空用例/唯一 ID/非空输入），逐条调用 `domainai.Completer`，单条失败不中断；
  - 断言大小写不敏感；`jsonKeys` 要求网关已解析出 JSON 对象且包含指定键；
  - 报告含 `total/passed/failed` 与逐条原因、提供方、模型、耗时。
- CLI：`cmd/metaweave-eval`
  - `-suite`、`-base-url`、`-model` 必填；`-capability`/`-data-class` 可覆盖套件声明；
  - `-timeout` 默认 30s；`-report` 可把 JSON 报告写入文件；
  - API Key 只从 `METAWEAVE_EVAL_API_KEY` 读取，不出现在命令行与日志；
  - 有失败用例时退出码 1，参数/套件错误退出码 2。
- 示例套件：`samples/ai-eval/ticket-classification.json`（分类、JSON 结构、注入式输入的禁止内容断言）。

## 3. 安全边界

- 评测使用 `public/internal/sensitive` 全等级允许的提供方配置，但套件应只放合成或脱敏样例；不得把生产患者数据写入仓库。
- 评测结果只证明“该模型/提示/套件组合”的行为，不自动改变线上 AI 动作、配额或降级策略。
- 注入类用例只验证输出不泄露固定敏感标记；真正的权限隔离仍由领域服务与网关数据分级保证。

## 4. 验证

```bash
go test ./internal/app/ai/eval ./cmd/metaweave-eval -count=1
METAWEAVE_EVAL_API_KEY=... go run ./cmd/metaweave-eval \
  -suite samples/ai-eval/ticket-classification.json \
  -base-url https://provider.example/v1 -model <model> -report /tmp/ai-eval.json
```

2026-12-13 实测：

- `TestRunPassesAndDefaultsDataClass`：默认数据等级 internal、系统提示与消息映射、通过判定。
- `TestRunReportsFailuresWithoutAborting`：缺少内容、禁止内容、JSON 缺键、调用失败均记失败且不中断。
- `TestRunRejectsInvalidSuites`：空名称/能力、空用例、重复 ID、空输入、空 completer 均拒绝。
- `TestRunEvaluatesSuiteAgainstProvider`、`TestRunMarksAssertionFailures`、`TestRunRequiresFlags`：CLI 对桩 OpenAI 服务的通过/失败路径与必填参数。
- `make check`、`go vet` 通过。

## 5. 未覆盖

RAG 检索与引用、工具白名单执行、异步慢任务、评测集版本基线、告警与独立降级记录仍属 DEF-042；本项只交付离线评测的最小闭环。
