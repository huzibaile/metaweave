# S4-010：发布制品 SBOM 生成

> 类型：发布工程/供应链　版本：v0.1.0　状态：已完成　创建日期：2026-12-13
> 风险级别：R1（测试环境）　关联需求：NFR-SEC-03　关联：[ADR-024](../02-architecture/adr/ADR-024-s4-package-manifest-and-installation.md)、[S4-009](S4-009-package-manifest-signature.md)

## 1. 目标

每次发布离线制品时生成 CycloneDX 1.5 SBOM，记录 `go.sum` 固定的直接与间接
模块版本；SBOM 与二进制、迁移一起打包，并在发布清单中记录摘要，供制品晋升
和漏洞响应比对。

## 2. 生成方式

```bash
make sbom
# 等价于
go run ./cmd/metaweave-sbom -o dist/sbom.cdx.json -version "$VERSION"
```

生成器只读 `go.mod`/`go.sum`，不访问网络，也不执行 `go list -m all`（离线环境
的模块缓存可能不完整）。`go.sum` 的 `/go.mod` 行只声明依赖图，不进入 SBOM；
同一 `module version` 去重。输出字段排序固定，同一 `go.sum` 重复生成字节一致。

`deploy/release/build-release.sh` 在打包前生成 `sbom.cdx.json` 并写入发布清单
`sbom_sha256`；制品校验 `tar -tzf` 确认 SBOM 存在。CI 的 `quality` 任务生成并
上传 `sbom` artifact。

## 3. 文档结构

```json
{
  "bomFormat": "CycloneDX",
  "specVersion": "1.5",
  "version": 1,
  "metadata": {
    "tools": [{"name": "metaweave-sbom", "version": "0.1.0"}],
    "component": {"type": "library", "name": "github.com/huzibaile/metaweave"}
  },
  "components": [
    {"type": "library", "name": "github.com/jackc/pgx/v5", "version": "v5.x.y", "purl": "pkg:golang/github.com/jackc/pgx/v5@v5.x.y"}
  ]
}
```

## 4. 验证

- `TestParseAndGenerateDeterministicSBOM`：模块去重、替换版本、按名称排序、重复生成字节一致。
- `TestParseGoSum`：跳过 `/go.mod` 行、去重、空文件报错。
- 本地 `go run ./cmd/metaweave-sbom -o /tmp/sbom-test.json -version test` 生成约 8 KB JSON；`make check` 全绿。

## 5. 边界

- 只覆盖 Go 模块，不包含基础镜像、系统包或构建工具链；容器镜像 SBOM 待制品仓库阶段补充。
- 不含许可证、哈希与漏洞状态；漏洞扫描在 CI/发布流水线外接。
- SBOM 不是签名制品：完整性依赖发布包 SHA-256 与包清单签名（S4-009）。
