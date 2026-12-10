# S5-004：不可变离线制品

> 类型：工程实施任务　版本：v0.1.0　状态：已完成　创建日期：2026-12-11
> 风险级别：R1（构建脚本与制品打包，不改运行逻辑）
> 关联需求：OPS-001、NFR-OPS-01
> 关联：[部署发布与运维](../05-operations/deployment-release-and-operations.md)、[S5-002](S5-002-backup-restore-drill.md)

## 1. 目标

让发布物成为"构建一次、多处晋升"的不可变制品，而不是在目标环境重新编译：固定构建参数、附带迁移与运维脚本、生成 SHA-256 摘要与发布清单；目标环境只校验摘要。

## 2. 交付

- [`deploy/release/build-release.sh`](../../deploy/release/build-release.sh)：
  - `CGO_ENABLED=0` 静态构建 Linux 二进制（`-trimpath -buildvcs=false -ldflags "-s -w"`）；
  - 打包二进制、`migrations/*.sql`、备份/恢复/账号脚本与 `README-RELEASE.txt`；
  - 生成 `release-manifest.json`（版本、平台、提交、Go 版本、构建时间、二进制摘要）与 `*.tar.gz.sha256`；
  - 自检：tar 内包含二进制与首个迁移，`sha256sum -c` 通过。
- `make release VERSION=0.1.0` 入口；`dist/` 加入 `.gitignore`，制品不进入仓库。

## 3. 验证（2026-12-11，本地 Linux 交叉构建）

```
metaweave-0.1.0-linux-amd64/
  bin/metaweave
  migrations/*.sql
  scripts/{backup,restore,grant-app-role,provision-postgres}.sh
  README-RELEASE.txt
  release-manifest.json

{
  "version": "0.1.0",
  "goos": "linux", "goarch": "amd64",
  "commit": "4938adcdd67155d3d41e1437dac7a2a7dda0fc03",
  "go": "go1.27.4",
  "binary_sha256": "efdd424766a559c059a0ba1e178941abe3d2577b8fb4f1e3b86161fcb8942075"
}
sha256sum -c metaweave-0.1.0-linux-amd64.tar.gz.sha256 → OK
```

## 4. 边界

- 当前是"构建可复现的第一步"：未做位级可复现（tar 时间戳、Go 构建非确定）、未签名、未接 SBOM/扫描；这些属于发布流水线建设。
- 制品的晋升、回滚与摘要核对流程仍靠人工；`update-from-git.sh`（测试环境）与制品部署并存，生产应只走制品。
- 制品不含配置与密钥，配置由目标环境注入。
