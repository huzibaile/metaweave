// Package sbom 生成 CycloneDX 1.5 软件物料清单（SBOM）。
//
// 输入是 `go list -m -json all` 的模块流；输出只包含模块名、
// 版本与 Go 包 URL，按名称排序以保证可重复。生成器不依赖
// 第三方库，可在离线构建环境运行。
package sbom

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"sort"
	"strings"
)

// Module 是 `go list -m -json` 的一个模块记录。
type Module struct {
	Path    string  `json:"Path"`
	Version string  `json:"Version"`
	Main    bool    `json:"Main"`
	Replace *Module `json:"Replace,omitempty"`
}

// BOM 是 CycloneDX 1.5 文档。
type BOM struct {
	BOMFormat   string      `json:"bomFormat"`
	SpecVersion string      `json:"specVersion"`
	Version     int         `json:"version"`
	Metadata    Metadata    `json:"metadata"`
	Components  []Component `json:"components"`
}

// Metadata 描述生成工具与主模块。
type Metadata struct {
	Timestamp string     `json:"-"`
	Tools     []Tool     `json:"tools"`
	Component *Component `json:"component,omitempty"`
}

// Tool 是生成 SBOM 的工具。
type Tool struct {
	Name    string `json:"name"`
	Version string `json:"version,omitempty"`
}

// Component 是一个软件组件。
type Component struct {
	Type    string `json:"type"`
	Name    string `json:"name"`
	Version string `json:"version,omitempty"`
	PURL    string `json:"purl,omitempty"`
}

// ParseGoSum 从 go.sum 提取已固定版本的模块列表。`/go.mod`
// 条目只记录依赖图声明，不属于构建内容，予以跳过；同一
// 模块以 "module version" 去重。
func ParseGoSum(r io.Reader) ([]Module, error) {
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	seen := make(map[string]struct{})
	var modules []Module
	for scanner.Scan() {
		fields := strings.Fields(scanner.Text())
		if len(fields) != 3 {
			continue
		}
		path, version := fields[0], fields[1]
		if strings.HasSuffix(version, "/go.mod") {
			continue
		}
		key := path + "@" + version
		if _, dup := seen[key]; dup {
			continue
		}
		seen[key] = struct{}{}
		modules = append(modules, Module{Path: path, Version: version})
	}
	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("read go.sum: %w", err)
	}
	if len(modules) == 0 {
		return nil, fmt.Errorf("go.sum contains no module entries")
	}
	return modules, nil
}

// ParseModules 解码 `go list -m -json all` 的连续 JSON 对象。
func ParseModules(r io.Reader) ([]Module, error) {
	decoder := json.NewDecoder(r)
	var modules []Module
	for {
		var module Module
		if err := decoder.Decode(&module); err == io.EOF {
			break
		} else if err != nil {
			return nil, fmt.Errorf("decode module stream: %w", err)
		}
		if strings.TrimSpace(module.Path) == "" {
			return nil, fmt.Errorf("module path must not be empty")
		}
		if module.Replace != nil {
			module.Version = module.Replace.Version
			if strings.TrimSpace(module.Path) == "" {
				module.Path = module.Replace.Path
			}
		}
		modules = append(modules, module)
	}
	return modules, nil
}

// Generate 生成确定性 CycloneDX 文档。主模块进入 metadata.component，
// 其余模块进入 components；无版本的模块（本地替换）以 0.0.0 表示。
func Generate(modules []Module, toolName, toolVersion string) ([]byte, error) {
	if strings.TrimSpace(toolName) == "" {
		return nil, fmt.Errorf("tool name is required")
	}
	seen := make(map[string]struct{}, len(modules))
	components := make([]Component, 0, len(modules))
	var main *Component
	for _, module := range modules {
		path := strings.TrimSpace(module.Path)
		version := strings.TrimSpace(module.Version)
		if version == "" {
			version = "0.0.0"
		}
		key := path + "@" + version
		if _, dup := seen[key]; dup {
			continue
		}
		seen[key] = struct{}{}
		component := Component{
			Type:    "library",
			Name:    path,
			Version: version,
		}
		if module.Version != "" {
			component.PURL = "pkg:golang/" + path + "@" + version
		}
		if module.Main {
			copy := component
			main = &copy
			continue
		}
		components = append(components, component)
	}
	sort.Slice(components, func(i, j int) bool {
		if components[i].Name == components[j].Name {
			return components[i].Version < components[j].Version
		}
		return components[i].Name < components[j].Name
	})
	document := BOM{
		BOMFormat:   "CycloneDX",
		SpecVersion: "1.5",
		Version:     1,
		Metadata: Metadata{
			Tools:     []Tool{{Name: toolName, Version: toolVersion}},
			Component: main,
		},
		Components: components,
	}
	return json.MarshalIndent(&document, "", "  ")
}
