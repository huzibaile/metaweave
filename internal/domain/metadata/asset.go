package metadata

import "time"

// PackageAsset 是包目录制品中的一个文件。
//
// 资产按元数据版本保存，随发布版本切换；回滚时旧版本
// 的资产仍然可用。
type PackageAsset struct {
	// Path 是相对于包根的路径，固定以 assets/ 开头。
	Path string
	// MediaType 是响应 Content-Type。
	MediaType string
	// Size 是未压缩字节数。
	Size int64
	// SHA256 是内容摘要的十六进制形式。
	SHA256 string
	// Content 是文件内容。
	Content []byte
	// CreatedAt 是写入时间。
	CreatedAt time.Time
}
