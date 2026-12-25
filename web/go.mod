// 仅作为模块边界：避免根模块的 `go test ./...` / `go vet ./...` 扫描 web/node_modules
// 中随 npm 依赖附带的 Go 源码。web/ 本身不含 Go 包。
module github.com/huzibaile/metaweave/web

go 1.27
