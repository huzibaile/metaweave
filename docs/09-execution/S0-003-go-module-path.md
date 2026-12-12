# S0-003：Go module 路径复审

> 类型：治理/构建基线　版本：v0.1.0　状态：已完成　创建日期：2026-12-13
> 风险级别：R0（仅构建路径）
> 关联需求：ENG-001、DEF-033
> 关联：[ADR-018](../02-architecture/adr/ADR-018-s0-engineering-baseline.md)、[S0-002](S0-002-github-remote-and-ci.md)

## 1. 决议

- 仓库已公开：`https://github.com/huzibaile/metaweave`。
- `go.mod` 模块路径由 `metaweave` 改为 `github.com/huzibaile/metaweave`，全部内部 import 同步替换。
- `manifest.apiVersion` **保持** `metaweave/v1alpha1`。它是包清单的独立契约版本，不是 Go 模块路径；修改会破坏既有样板包与外部制品，列为合同级冻结项。

## 2. 变更范围

| 项 | 变化 |
| --- | --- |
| `go.mod` `module` | `github.com/huzibaile/metaweave` |
| Go 源码内部 import（79 个文件） | 统一加 `github.com/huzibaile/metaweave/` 前缀 |
| `domain.ManifestAPIVersion` | 保持 `metaweave/v1alpha1` |
| 样例清单 `samples/*/package.json` | 不变（仍为 `metaweave/v1alpha1`） |
| CI、Makefile、Dockerfile | 无路径硬编码，不需要修改 |

## 3. 复审触发条件

- 仓库迁移/改名：需再次复审并保留旧路径兼容层（或一次性迁移说明）。
- 拆分多模块：按子模块路径重新决议。
- 清单契约版本升级：走独立 ADR，不与模块路径绑定。

## 4. 验证

```bash
go build ./...
go test ./... && go vet ./... && make check
METAWEAVE_TEST_DATABASE_URL='postgresql://metaweave@127.0.0.1:55432/metaweave_test?sslmode=disable' \
  go test -tags=integration -count=1 ./internal/adapter/postgres/integration/
```

2026-12-13 实测：模块重命名后全量单测、真库集成（含样例包安装）、`go vet`、`make check` 通过。

## 5. 关闭证据

- 提交：`build: move module path to repository URL`。
- 决议记录：本文件；`manifest.apiVersion` 保持不变的兼容理由已冻结。
