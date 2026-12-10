// Package id 仅使用标准库生成 UUID v4 字符串。
package id

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
)

// New 返回 UUID v4 字符串。
func New() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		// crypto/rand 在健康的系统上不应失败；此处 panic 以暴露配置错误。
		panic(fmt.Sprintf("failed to read random bytes: %v", err))
	}
	b[6] = (b[6] & 0x0f) | 0x40 // 版本 4
	b[8] = (b[8] & 0x3f) | 0x80 // RFC4122 变体
	return fmt.Sprintf("%s-%s-%s-%s-%s",
		hex.EncodeToString(b[0:4]),
		hex.EncodeToString(b[4:6]),
		hex.EncodeToString(b[6:8]),
		hex.EncodeToString(b[8:10]),
		hex.EncodeToString(b[10:16]),
	)
}
