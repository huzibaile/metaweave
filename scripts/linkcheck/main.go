// Command linkcheck 检查仓库内 Markdown 相对链接是否指向
// 真实文件。外部 URL、纯锚点和 mailto 不检查。
package main

import (
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

var linkPattern = regexp.MustCompile(`!?\[[^\]]*\]\(([^)]+)\)`)

func main() {
	root := "."
	if len(os.Args) > 1 {
		root = os.Args[1]
	}
	broken, err := check(root)
	if err != nil {
		fmt.Fprintln(os.Stderr, "linkcheck:", err)
		os.Exit(1)
	}
	for _, item := range broken {
		fmt.Println(item)
	}
	if len(broken) > 0 {
		os.Exit(1)
	}
}

type brokenLink struct {
	file   string
	target string
}

func (b brokenLink) String() string {
	return fmt.Sprintf("%s: %s", b.file, b.target)
}

func check(root string) ([]string, error) {
	var broken []string
	err := filepath.Walk(root, func(path string, info os.FileInfo, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if info.IsDir() {
			if strings.HasPrefix(info.Name(), ".") || info.Name() == "node_modules" || info.Name() == "bin" || info.Name() == "dist" {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.EqualFold(filepath.Ext(path), ".md") {
			return nil
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		base := filepath.Dir(path)
		for _, match := range linkPattern.FindAllStringSubmatch(string(raw), -1) {
			target := cleanTarget(match[1])
			if target == "" || isExternal(target) {
				continue
			}
			resolved := filepath.Join(base, filepath.FromSlash(target))
			if _, err := os.Stat(resolved); err != nil {
				rel, relErr := filepath.Rel(root, path)
				if relErr != nil {
					rel = path
				}
				broken = append(broken, filepath.ToSlash(rel)+": "+target)
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	sort.Strings(broken)
	return broken, nil
}

func cleanTarget(raw string) string {
	target := strings.TrimSpace(raw)
	if idx := strings.IndexAny(target, " \t"); idx >= 0 {
		target = target[:idx]
	}
	target = strings.Trim(target, "<>")
	if idx := strings.IndexByte(target, '#'); idx >= 0 {
		target = target[:idx]
	}
	if decoded, err := url.PathUnescape(target); err == nil {
		target = decoded
	}
	return target
}

func isExternal(target string) bool {
	lower := strings.ToLower(target)
	for _, prefix := range []string{"http://", "https://", "mailto:", "tel:", "//"} {
		if strings.HasPrefix(lower, prefix) {
			return true
		}
	}
	return false
}
