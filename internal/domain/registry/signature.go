package registry

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"

	domainmeta "github.com/huzibaile/metaweave/internal/domain/metadata"
)

// ManifestDigest 返回清单规范字节的 SHA-256 小写十六进制摘要。它与 ADR-043
// 签名覆盖的字节完全相同（不包含 Signature，包含其余全部字段）。
func ManifestDigest(manifest *domainmeta.Manifest) (string, error) {
	canonical, err := manifest.CanonicalBytes()
	if err != nil {
		return "", fmt.Errorf("%w: manifest cannot be canonicalized: %v", ErrInvalidInput, err)
	}
	sum := sha256.Sum256(canonical)
	return hex.EncodeToString(sum[:]), nil
}

// CanonicalManifest 返回与签名口径一致的规范 JSON 字节（不含 Signature）。
func CanonicalManifest(manifest *domainmeta.Manifest) ([]byte, error) {
	canonical, err := manifest.CanonicalBytes()
	if err != nil {
		return nil, fmt.Errorf("%w: manifest cannot be canonicalized: %v", ErrInvalidInput, err)
	}
	return canonical, nil
}

// VerifyManifestSignature 按 ADR-043 验证 manifest 的 Ed25519 签名。
// 调用方负责提供已验证的 trusted public key；key 的信任/吊销策略由服务层处理。
// 仅接受 algorithm=ed25519 与 64 字节签名，base64 为标准编码。
func VerifyManifestSignature(manifest *domainmeta.Manifest, publicKey ed25519.PublicKey) error {
	if manifest.Signature == nil {
		return ErrSignatureRequired
	}
	if manifest.Signature.Algorithm != "ed25519" {
		return fmt.Errorf("%w: unsupported signature algorithm %q", ErrInvalidSignature, manifest.Signature.Algorithm)
	}
	if len(publicKey) != ed25519.PublicKeySize {
		return fmt.Errorf("%w: invalid trusted public key", ErrInvalidSignature)
	}
	signature, err := base64.StdEncoding.DecodeString(manifest.Signature.Value)
	if err != nil {
		return fmt.Errorf("%w: signature is not standard base64", ErrInvalidSignature)
	}
	if len(signature) != ed25519.SignatureSize {
		return fmt.Errorf("%w: signature must be %d bytes", ErrInvalidSignature, ed25519.SignatureSize)
	}
	canonical, err := manifest.CanonicalBytes()
	if err != nil {
		return fmt.Errorf("%w: manifest cannot be canonicalized: %v", ErrInvalidSignature, err)
	}
	if !ed25519.Verify(publicKey, canonical, signature) {
		return fmt.Errorf("%w: cryptographic verification failed", ErrInvalidSignature)
	}
	return nil
}

// DecodePublicKey 解析标准 Base64 的 32 字节 Ed25519 公钥。
func DecodePublicKey(encoded string) (ed25519.PublicKey, error) {
	raw, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		return nil, fmt.Errorf("%w: public key is not standard base64", ErrInvalidInput)
	}
	if len(raw) != ed25519.PublicKeySize {
		return nil, fmt.Errorf("%w: Ed25519 public key must be %d bytes", ErrInvalidInput, ed25519.PublicKeySize)
	}
	return ed25519.PublicKey(raw), nil
}

// EncodePublicKey 返回标准 Base64 的 Ed25519 公钥。
func EncodePublicKey(publicKey ed25519.PublicKey) string {
	return base64.StdEncoding.EncodeToString(publicKey)
}

// ArchiveSHA256 返回 archive 原始字节的 SHA-256 小写十六进制摘要。
func ArchiveSHA256(archive []byte) string {
	sum := sha256.Sum256(archive)
	return hex.EncodeToString(sum[:])
}

// MarshalCanonicalArtifactManifest 返回存入 jsonb 的完整（含签名）规范 JSON。
// 使用 json.Marshal 固定字段顺序，读取时仍以 ManifestDigest 校验。
func MarshalCanonicalArtifactManifest(manifest *domainmeta.Manifest) ([]byte, error) {
	stored, err := json.Marshal(manifest)
	if err != nil {
		return nil, fmt.Errorf("%w: manifest cannot be encoded: %v", ErrInvalidInput, err)
	}
	return stored, nil
}
