// Package webui 嵌入由 web/ 目录构建出来的前端单页应用。
package webui

import (
	"embed"
	"io/fs"
)

// dist 是 Vite 构建产物目录，由 `make web-build` 生成并随仓库提交，
// 使 `go build` 不依赖 Node 环境即可得到完整的控制台。
//
//go:embed dist
var dist embed.FS

// Assets 返回以 dist 为根的静态资源文件系统。
func Assets() fs.FS {
	sub, err := fs.Sub(dist, "dist")
	if err != nil {
		// dist 在编译期已由 go:embed 保证存在，这里不应发生。
		panic(err)
	}
	return sub
}
