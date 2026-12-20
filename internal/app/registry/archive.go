package registry

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"regexp"
	"strings"

	domainmeta "github.com/huzibaile/metaweave/internal/domain/metadata"
	domain "github.com/huzibaile/metaweave/internal/domain/registry"
)

// 这些限制与既有安装入口（package_archive.go）保持一致，避免注册表接受一个
// 安装入口必定拒绝的 ZIP 包。它们是解压后的限制，不是压缩包大小限制。
const (
	maxArchiveAssetFiles     = 200
	maxArchiveAssetFileBytes = 5 << 20
	maxArchiveAssetTotal     = 20 << 20
	maxArchiveManifestBytes  = 1 << 20
)

var archiveAssetPathPattern = regexp.MustCompile(`^assets/[A-Za-z0-9][A-Za-z0-9._/-]*$`)

type archiveAsset struct {
	Path   string
	SHA256 string
	Size   int64
}

// verifyArchiveBinding 在复用 ADR-043 的清单签名之外，把 archive 字节与已签名
// 清单绑定：
//   - manifest.Assets 非空时，archive 必须是 ZIP 包，且包内根 manifest.json 与
//     提交的（含签名的）清单语义一致，解压出的 assets/** 与声明的路径、SHA-256
//     一一对应；缺失、额外文件、摘要不符、超限均拒绝。
//   - manifest.Assets 为空时，非 ZIP 的 archive 被视为不透明载荷 blob（由
//     注册表摘要与不可变版本记录保护）；若 archive 是 ZIP，则仍按包格式校验，
//     防止夹带未签名文件。
func verifyArchiveBinding(manifest *domainmeta.Manifest, storedManifest, archive []byte) error {
	if len(archive) == 0 {
		return fmt.Errorf("%w: archive is required", domain.ErrInvalidInput)
	}
	if !looksLikeZIP(archive) {
		if len(manifest.Assets) > 0 {
			return fmt.Errorf("%w: signed manifest declares assets but archive is not a ZIP package", domain.ErrInvalidInput)
		}
		return nil
	}
	embeddedManifest, actualAssets, err := readRegistryArchive(archive)
	if err != nil {
		if len(manifest.Assets) == 0 {
			return fmt.Errorf("%w: archive is a ZIP but not a valid package archive: %v", domain.ErrInvalidInput, err)
		}
		return fmt.Errorf("%w: archive does not match the signed manifest assets: %v", domain.ErrInvalidInput, err)
	}
	var embedded domainmeta.Manifest
	if err := json.Unmarshal(embeddedManifest, &embedded); err != nil {
		return fmt.Errorf("%w: manifest.json inside archive is not valid JSON: %v", domain.ErrInvalidInput, err)
	}
	if err := embedded.Validate(); err != nil {
		return fmt.Errorf("%w: manifest.json inside archive is invalid: %v", domain.ErrInvalidInput, err)
	}
	embeddedCanonical, err := json.Marshal(&embedded)
	if err != nil {
		return fmt.Errorf("%w: manifest.json inside archive cannot be encoded: %v", domain.ErrInvalidInput, err)
	}
	if !bytes.Equal(embeddedCanonical, storedManifest) {
		return fmt.Errorf("%w: manifest.json inside archive does not match the submitted signed manifest", domain.ErrInvalidInput)
	}
	if err := verifyArchiveAssets(manifest.Assets, actualAssets); err != nil {
		return err
	}
	return nil
}

func looksLikeZIP(raw []byte) bool {
	if len(raw) < 4 || raw[0] != 'P' || raw[1] != 'K' {
		return false
	}
	return (raw[2] == 3 && raw[3] == 4) || (raw[2] == 5 && raw[3] == 6) || (raw[2] == 7 && raw[3] == 8)
}

func verifyArchiveAssets(declared []domainmeta.ManifestAsset, actual []archiveAsset) error {
	if len(declared) != len(actual) {
		return fmt.Errorf("%w: archive has %d assets, signed manifest declares %d", domain.ErrInvalidInput, len(actual), len(declared))
	}
	byPath := make(map[string]archiveAsset, len(actual))
	for _, asset := range actual {
		byPath[asset.Path] = asset
	}
	for _, asset := range declared {
		found, ok := byPath[asset.Path]
		if !ok {
			return fmt.Errorf("%w: archive is missing declared asset %q", domain.ErrInvalidInput, asset.Path)
		}
		if found.SHA256 != asset.SHA256 {
			return fmt.Errorf("%w: archive asset %q does not match its declared SHA-256", domain.ErrInvalidInput, asset.Path)
		}
	}
	return nil
}

// readRegistryArchive 是对既有 package_archive.go 同口径的安全只读实现（不能
// 从 app 层 import adapter 包）。只读取必要字节，限制条目数、单文件与总解压量。
func readRegistryArchive(raw []byte) ([]byte, []archiveAsset, error) {
	if len(raw) == 0 || int64(len(raw)) > domain.HardMaxArchiveBytes {
		return nil, nil, fmt.Errorf("archive size must be within 1..%d bytes", domain.HardMaxArchiveBytes)
	}
	reader, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
	if err != nil {
		return nil, nil, fmt.Errorf("not a readable ZIP archive: %v", err)
	}
	var (
		manifest    []byte
		hasManifest bool
		assets      []archiveAsset
		seenAssets  = make(map[string]struct{})
		totalBytes  uint64
	)
	for _, file := range reader.File {
		name := file.Name
		if strings.HasSuffix(name, "/") {
			continue
		}
		if file.Mode()&os.ModeSymlink != 0 {
			return nil, nil, fmt.Errorf("archive entry %q is a symlink", name)
		}
		if strings.Contains(name, "\\") || strings.HasPrefix(name, "/") || strings.Contains(name, "//") || hasDotDotSegment(name) {
			return nil, nil, fmt.Errorf("archive entry %q has an unsafe path", name)
		}
		switch {
		case name == "manifest.json":
			if hasManifest {
				return nil, nil, fmt.Errorf("archive contains duplicate manifest.json")
			}
			content, err := readArchiveEntry(file, maxArchiveManifestBytes)
			if err != nil {
				return nil, nil, fmt.Errorf("manifest.json: %v", err)
			}
			manifest = content
			hasManifest = true
		case archiveAssetPathPattern.MatchString(name):
			if len(assets) >= maxArchiveAssetFiles {
				return nil, nil, fmt.Errorf("archive contains more than %d assets", maxArchiveAssetFiles)
			}
			if _, exists := seenAssets[name]; exists {
				return nil, nil, fmt.Errorf("archive contains duplicate entry %q", name)
			}
			content, err := readArchiveEntry(file, maxArchiveAssetFileBytes)
			if err != nil {
				return nil, nil, fmt.Errorf("asset %q: %v", name, err)
			}
			totalBytes += uint64(len(content))
			if totalBytes > maxArchiveAssetTotal {
				return nil, nil, fmt.Errorf("archive assets exceed %d bytes after extraction", maxArchiveAssetTotal)
			}
			sum := sha256.Sum256(content)
			assets = append(assets, archiveAsset{
				Path:   name,
				SHA256: hex.EncodeToString(sum[:]),
				Size:   int64(len(content)),
			})
			seenAssets[name] = struct{}{}
		default:
			return nil, nil, fmt.Errorf("archive entry %q is not allowed (only manifest.json and assets/** are accepted)", name)
		}
	}
	if !hasManifest {
		return nil, nil, fmt.Errorf("archive is missing manifest.json at its root")
	}
	return manifest, assets, nil
}

func hasDotDotSegment(name string) bool {
	for _, segment := range strings.Split(name, "/") {
		if segment == ".." || segment == "." || segment == "" {
			return true
		}
	}
	return false
}

func readArchiveEntry(file *zip.File, limit int64) ([]byte, error) {
	if file.UncompressedSize64 > uint64(limit) {
		return nil, fmt.Errorf("declared size %d exceeds limit %d", file.UncompressedSize64, limit)
	}
	reader, err := file.Open()
	if err != nil {
		return nil, err
	}
	defer reader.Close()
	content, err := io.ReadAll(io.LimitReader(reader, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(content)) > limit {
		return nil, fmt.Errorf("uncompressed size exceeds limit %d", limit)
	}
	return content, nil
}
