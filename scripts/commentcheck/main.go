// commentcheck 检查仓库内 Go 代码注释是否使用中文。
//
// 规则：注释行（`//` 行注释与 `/* */` 块注释的说明文字）默认必须包含中文。
// 以下情况放行：
//   - 指令与生成标记：//go:build、//go:embed、//go:generate、//nolint、
//     //line、// Code generated 等指令；
//   - 仅含标识符、路径、URL、数字或标点的片段（如 // GetActionByName）；
//   - 空注释。
//
// 判定“英文散文”的方式：去掉上述放行项后，若仍出现两个及以上小写英文单词，
// 视为未翻译的英文注释并报错。
package main

import (
	"bufio"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"strings"
)

var (
	cjk        = regexp.MustCompile(`[\p{Han}]`)
	lowerWord  = regexp.MustCompile(`\b[a-z]{2,}\b`)
	plainToken = regexp.MustCompile(`^[A-Za-z0-9_./:+*\[\]()#<>=%\-]+$`)
)

func main() {
	root, err := os.Getwd()
	if err != nil {
		fail("cannot resolve working directory: %v", err)
	}

	cmd := exec.Command("git", "ls-files", "-z", "--", "*.go")
	cmd.Dir = root
	raw, err := cmd.Output()
	if err != nil {
		fail("git ls-files failed: %v", err)
	}

	var problems []string
	for _, file := range strings.Split(strings.TrimRight(string(raw), "\x00"), "\x00") {
		if file == "" {
			continue
		}
		if err := checkFile(file, &problems); err != nil {
			fail("read %s: %v", file, err)
		}
	}

	if len(problems) > 0 {
		for _, p := range problems {
			fmt.Fprintln(os.Stderr, p)
		}
		fail("%d English comments found; write comments in Chinese (see docs/03-engineering/development-standards.md)", len(problems))
	}
	fmt.Println("comment check passed")
}

func checkFile(file string, problems *[]string) error {
	f, err := os.Open(file)
	if err != nil {
		return err
	}
	defer f.Close()

	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	inBlock := false
	line := 0
	for scanner.Scan() {
		line++
		text := strings.TrimSpace(scanner.Text())

		var body string
		switch {
		case inBlock:
			if idx := strings.Index(text, "*/"); idx >= 0 {
				body = strings.TrimSpace(text[:idx])
				inBlock = false
			} else {
				body = strings.TrimSpace(strings.TrimPrefix(text, "*"))
			}
		case strings.HasPrefix(text, "//"):
			body = strings.TrimSpace(text[2:])
		case strings.HasPrefix(text, "/*"):
			if idx := strings.Index(text, "*/"); idx >= 0 {
				body = strings.TrimSpace(text[2:idx])
			} else {
				body = strings.TrimSpace(text[2:])
				inBlock = true
			}
		default:
			continue
		}

		if isExempt(body) {
			continue
		}
		if len(lowerWord.FindAllString(body, -1)) >= 2 {
			*problems = append(*problems, fmt.Sprintf("%s:%d: %s", file, line, text))
		}
	}
	return scanner.Err()
}

func isExempt(body string) bool {
	if body == "" || cjk.MatchString(body) {
		return true
	}
	for _, prefix := range []string{
		"go:", "+build", "line ", "nolint", "Code generated",
	} {
		if strings.HasPrefix(body, prefix) {
			return true
		}
	}
	return plainToken.MatchString(body)
}

func fail(format string, args ...any) {
	fmt.Fprintf(os.Stderr, format+"\n", args...)
	os.Exit(1)
}
