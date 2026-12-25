package webui

import (
	"io/fs"
	"net/http"
	"path"
	"strings"
)

// contentSecurityPolicy 是前端入口页的内容安全策略：前端只从同源加载脚本
// 与数据，样式允许内联（Element Plus 会写入行内样式）。
const contentSecurityPolicy = "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data: blob:; font-src 'self' data:; connect-src 'self'; object-src 'none'; base-uri 'self'; frame-ancestors 'none'"

// Handler 返回单页应用的处理器：命中构建产物中的静态文件就直接返回，
// 其余路径回退到 index.html，让前端路由在刷新后仍能到达。
func Handler() http.Handler {
	assets := Assets()
	index, err := fs.ReadFile(assets, "index.html")
	if err != nil {
		panic("webui: missing embedded index.html: " + err.Error())
	}
	files := http.FileServerFS(assets)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "same-origin")
		name := strings.TrimPrefix(path.Clean("/"+r.URL.Path), "/")
		if name == "" || name == "." {
			name = "index.html"
		}
		if info, statErr := fs.Stat(assets, name); statErr == nil && !info.IsDir() {
			if strings.HasPrefix(name, "assets/") {
				w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
			} else {
				w.Header().Set("Cache-Control", "no-cache")
			}
			if name == "index.html" {
				w.Header().Set("Content-Security-Policy", contentSecurityPolicy)
			}
			files.ServeHTTP(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-cache")
		w.Header().Set("Content-Security-Policy", contentSecurityPolicy)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(index)
	})
}
