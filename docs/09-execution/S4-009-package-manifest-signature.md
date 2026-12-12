# S4-009：包清单签名验证

> 类型：安全实施　版本：v0.1.0　状态：已完成　创建日期：2026-12-13
> 风险级别：R1（测试环境）　关联需求：NFR-SEC-03　关联：[ADR-043](../02-architecture/adr/ADR-043-package-manifest-signature.md)、[ADR-024](../02-architecture/adr/ADR-024-package-versioning-and-migration.md)

## 1. 目标

为包清单增加离线可验证的 Ed25519 签名：发布者签名，安装端按静态信任公钥
验证；拒绝篡改、未知密钥和（可配置）未签名清单。

## 2. 清单格式

```json
{
  "apiVersion": "metaweave/v1alpha1",
  "kind": "PackageManifest",
  "namespace": "crm",
  "name": "CRM Core",
  "packageKind": "industry",
  "version": "0.1.0",
  "signature": {
    "algorithm": "ed25519",
    "keyId": "release-2026",
    "value": "<base64 64 字节签名>"
  }
}
```

签名输入是去掉 `signature` 后的规范化 JSON（`Manifest.CanonicalBytes()`）；安装
摘要也基于同一字节，因此签名不影响 `digest`。结构校验拒绝非 `ed25519`、
空 `keyId`、非 Base64 或非 64 字节签名。

## 3. 配置

```bash
# 信任公钥表：keyId -> base64(32 字节 Ed25519 公钥)
METAWEAVE_PACKAGE_TRUSTED_KEYS='{"release-2026":"<base64-public-key>"}'
# 可选：拒绝未签名清单；开启时必须有至少一个信任公钥
METAWEAVE_REQUIRE_PACKAGE_SIGNATURE=true
```

未配置信任表时，未签名清单按原有行为安装；带签名清单因无法验证而被拒绝。
配置信任表但未开启强制时，未签名清单仍可安装，签名清单必须验签通过。

## 4. 签名流程

```bash
# 生成密钥（示例；私钥离线保存）
openssl genpkey -algorithm ED25519 -out release.key
openssl pkey -in release.key -pubout -outform DER | tail -c 32 | base64

# 签名清单
go run ./cmd/metaweave-sign \
  -key-id release-2026 \
  -private-key "$(base64 -w0 release.key.raw)" \
  -in package.json -out package.signed.json

# 安装
curl -XPOST .../api/v1/packages/install -d @package.signed.json
```

`-private-key` 接受 64 字节私钥或 32 字节种子，标准 Base64；工具会先校验
清单结构，再写入签名。

## 5. 安装行为

- 验签发生在结构校验之后、摘要计算与包行创建之前；失败返回
  `invalid metadata input`，不产生安装记录。
- 信任键缺失、签名被篡改、签名格式非法均拒绝。
- 未签名且未强制时保持兼容；强制时拒绝并提示必须签名。
- 审计沿用安装记录（成功/失败、actor、digest），签名本身不写入审计载荷。

## 6. 验证

- `TestInstallPackageAcceptsTrustedSignature`
- `TestInstallPackageRejectsTamperedSignature`
- `TestInstallPackageRejectsUntrustedKey`
- `TestInstallPackageRequiresSignatureWhenConfigured`
- `TestInstallPackageAllowsUnsignedWhenNotRequired`
- `TestInstallPackageRejectsSignedManifestWithoutTrust`
- `TestLoadPackageTrust`、`TestLoadRejectsInvalidPackageTrust`
- `cmd/metaweave-sign`：`TestRunSignsManifest`、`TestRunRejectsMissingKey`

## 7. 边界

- 未实现包仓库、签名制品分发、SBOM、时间戳与吊销列表；信任表为静态配置。
- 私钥管理依赖发布方离线流程，平台不托管私钥。
- 签名不改变安装权限与数据分级，仍需主体授权与操作审计。
