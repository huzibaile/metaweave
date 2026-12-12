package v1

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"mime"
	"os"
	"path"
	"regexp"
	"strings"

	domainmeta "github.com/huzibaile/metaweave/internal/domain/metadata"
)

const (
	// MaxPackageArchiveBytes 是上传 ZIP 的压缩后上限。
	MaxPackageArchiveBytes = 10 << 20
	// maxAssetFiles 是单个包允许的资产文件数。
	maxAssetFiles = 200
	// maxAssetFileBytes 是单个资产解压后的上限。
	maxAssetFileBytes = 5 << 20
	// maxAssetTotalBytes 是所有资产解压后的总上限。
	maxAssetTotalBytes = 20 << 20
	// maxManifestBytes 是 manifest.json 的上限。
	maxManifestBytes = 1 << 20
)

// ErrInvalidArchive 表示包归档格式或安全校验失败。
var ErrInvalidArchive = errors.New("invalid package archive")

var assetPathPattern = regexp.MustCompile(`^assets/[A-Za-z0-9][A-Za-z0-9._/-]*$`)

// readPackageArchive 解压并校验目录制品，返回清单字节与资产。
//
// 格式：根目录必须且只能有一个 manifest.json；其余文件位于
// assets/ 下，路径不允许 ..、反斜杠、绝对路径或符号链接。
func readPackageArchive(raw []byte) ([]byte, []domainmeta.PackageAsset, error) {
	if len(raw) == 0 || len(raw) > MaxPackageArchiveBytes {
		return nil, nil, fmt.Errorf("%w: archive must be between 1 byte and %d bytes", ErrInvalidArchive, MaxPackageArchiveBytes)
	}
	reader, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
	if err != nil {
		return nil, nil, fmt.Errorf("%w: %v", ErrInvalidArchive, err)
	}
	var manifest []byte
	assets := make([]domainmeta.PackageAsset, 0, len(reader.File))
	seen := make(map[string]bool, len(reader.File))
	var total, totalActual uint64
	for _, file := range reader.File {
		name := file.Name
		if file.FileInfo().IsDir() || strings.HasSuffix(name, "/") {
			continue
		}
		if file.Mode()&os.ModeSymlink != 0 {
			return nil, nil, fmt.Errorf("%w: symlink %q is not allowed", ErrInvalidArchive, name)
		}
		if name == "manifest.json" {
			if manifest != nil {
				return nil, nil, fmt.Errorf("%w: duplicate manifest.json", ErrInvalidArchive)
			}
			content, err := readArchiveFile(file, maxManifestBytes)
			if err != nil {
				return nil, nil, err
			}
			manifest = content
			continue
		}
		if !assetPathPattern.MatchString(name) || strings.Contains(name, "..") || strings.Contains(name, "\\") || strings.Contains(name, "//") {
			return nil, nil, fmt.Errorf("%w: asset path %q is not allowed", ErrInvalidArchive, name)
		}
		if seen[name] {
			return nil, nil, fmt.Errorf("%w: duplicate asset path %q", ErrInvalidArchive, name)
		}
		seen[name] = true
		if len(assets) >= maxAssetFiles {
			return nil, nil, fmt.Errorf("%w: more than %d asset files", ErrInvalidArchive, maxAssetFiles)
		}
		if file.UncompressedSize64 > maxAssetFileBytes {
			return nil, nil, fmt.Errorf("%w: asset %q exceeds %d bytes", ErrInvalidArchive, name, maxAssetFileBytes)
		}
		total += file.UncompressedSize64
		if total > maxAssetTotalBytes {
			return nil, nil, fmt.Errorf("%w: assets exceed %d bytes in total", ErrInvalidArchive, maxAssetTotalBytes)
		}
		content, err := readArchiveFile(file, maxAssetFileBytes)
		if err != nil {
			return nil, nil, err
		}
		if uint64(len(content)) > maxAssetTotalBytes-totalActual {
			return nil, nil, fmt.Errorf("%w: assets exceed %d bytes in total", ErrInvalidArchive, maxAssetTotalBytes)
		}
		totalActual += uint64(len(content))
		digest := sha256.Sum256(content)
		assets = append(assets, domainmeta.PackageAsset{
			Path:      name,
			MediaType: mediaType(path.Ext(name)),
			Size:      int64(len(content)),
			SHA256:    hex.EncodeToString(digest[:]),
			Content:   content,
		})
	}
	if manifest == nil {
		return nil, nil, fmt.Errorf("%w: manifest.json is required at archive root", ErrInvalidArchive)
	}
	return manifest, assets, nil
}

func readArchiveFile(file *zip.File, limit int64) ([]byte, error) {
	reader, err := file.Open()
	if err != nil {
		return nil, fmt.Errorf("%w: open %q: %v", ErrInvalidArchive, file.Name, err)
	}
	defer reader.Close()
	content, err := io.ReadAll(io.LimitReader(reader, limit+1))
	if err != nil {
		return nil, fmt.Errorf("%w: read %q: %v", ErrInvalidArchive, file.Name, err)
	}
	if int64(len(content)) > limit {
		return nil, fmt.Errorf("%w: %q exceeds %d bytes", ErrInvalidArchive, file.Name, limit)
	}
	return content, nil
}

func mediaType(extension string) string {
	if value := mime.TypeByExtension(extension); value != "" {
		return value
	}
	return "application/octet-stream"
}
