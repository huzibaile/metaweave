# S4-010：包目录制品（ZIP）安装与资产读取

> 类型：包交付　版本：v0.1.0　状态：已完成　创建日期：2026-12-13
> 风险级别：R2（接收外部归档并持久化文件）
> 关联需求：PKG-001、DEF-038
> 关联：[ADR-045](../02-architecture/adr/ADR-045-package-directory-artifacts.md)、[ADR-024](../02-architecture/adr/ADR-024-s4-package-manifest-and-installation.md)、[S4-001](S4-001-package-manifest-and-installation.md)

## 1. 目标

在不改变单文件清单语义的前提下，支持 ZIP 目录制品：`manifest.json` + `assets/`，并保证格式、限额、原子性与资产读取安全可验证。

## 2. 实现

- 解析与校验：`internal/adapter/httpapi/v1/package_archive.go`
  - 仅接受根 `manifest.json` 与 `assets/**`；拒绝符号链接、`..`、反斜杠、绝对路径、重复路径与根目录杂项文件；
  - 压缩包 10 MiB、资产 200 个、单文件 5 MiB、总量 20 MiB；声明大小与实际读取双重校验。
- 安装：`POST /packages/install` 支持 `application/zip`；`metadata.InstallPackageWithAssets` 在原有事务内写资产。
- 存储：迁移 `000021_s4_package_assets.sql`（`mw_package_asset`，按 revision 唯一 `(revision_id, path)`，`ON DELETE CASCADE`）。
- 读取：`GET /apps/{namespace}/assets/{path}`，只读当前发布版本；nosniff、CSP sandbox、ETag/304、非图片附件下载。
- 冲突：版本摘要绑定清单与资产摘要；同版本不同资产返回冲突且不改变已发布内容。

## 3. 验证

```bash
go test ./internal/adapter/httpapi/v1 ./internal/app/metadata ./internal/adapter/postgres/metadata -count=1
METAWEAVE_TEST_DATABASE_URL='postgresql://metaweave@127.0.0.1:55432/metaweave_test?sslmode=disable' \
  go test -tags=integration ./internal/adapter/postgres/integration -run TestPackageAssets -count=1
```

2026-12-13 实测：

- `TestReadPackageArchive`：清单与嵌套资产、媒体类型、摘要、大小。
- `TestReadPackageArchiveRejectsUnsafeInput`：缺清单、重复清单、根文件、路径穿越、反斜杠、符号链接、重复资产。
- `TestReadPackageArchiveEnforcesLimits`：资产数量与单文件上限。
- `TestInstallPackageZIPEndpoint`、`TestInstallPackageZIPEndpointRejectsInvalidArchive`：HTTP 200/400。
- `TestGetPackageAssetEndpoint`、`TestGetPackageAssetNotModified`：资产读取头与 304。
- `TestPackageAssetsAreVersionedAndServed`（真库）：安装后可读、同版本资产冲突回滚且原资产不变。
- `TestPackageAssetsFollowPublishedRevision`（真库）：升级切换资产、回滚恢复旧资产。
- `make check` 与全量集成测试通过。

## 4. 已有限制

- 资产摘要写入清单 `assets[]` 并由清单签名覆盖，安装端逐项校验；
- 无资产容量配额与删除回收；按版本保留以支持回滚。
