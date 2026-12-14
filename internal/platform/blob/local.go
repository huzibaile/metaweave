// Package blob 提供文档版本的内容寻址本地存储。
//
// 文件以 SHA-256 摘要命名并按前两级十六进制前缀分目录，
// 同一内容只落盘一次；数据库只保存摘要键，因此 blob 目录
// 可以独立于数据库备份与迁移。
package blob

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
)

// ErrInvalidKey 表示键不符合内容寻址格式。
var ErrInvalidKey = errors.New("invalid blob key")

var keyPattern = regexp.MustCompile(`^[0-9a-f]{2}/[0-9a-f]{2}/[0-9a-f]{64}$`)

// Store 是内容寻址的本地文件存储。
type Store struct {
	root string
}

// NewLocal 创建并返回根目录为 root 的存储；目录不存在时自动创建。
func NewLocal(root string) (*Store, error) {
	if root == "" {
		return nil, fmt.Errorf("blob root is empty")
	}
	abs, err := filepath.Abs(root)
	if err != nil {
		return nil, fmt.Errorf("resolve blob root: %w", err)
	}
	if err := os.MkdirAll(abs, 0o750); err != nil {
		return nil, fmt.Errorf("create blob root: %w", err)
	}
	return &Store{root: abs}, nil
}

// Root 返回存储根目录的绝对路径。
func (s *Store) Root() string { return s.root }

// Put 写入内容并返回摘要、字节数与存储键。相同内容幂等覆盖。
func (s *Store) Put(r io.Reader) (sha string, size int64, key string, err error) {
	tmp, err := os.CreateTemp(s.root, ".upload-*")
	if err != nil {
		return "", 0, "", fmt.Errorf("create blob temp: %w", err)
	}
	tmpName := tmp.Name()
	defer func() {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
	}()

	hasher := sha256.New()
	size, err = io.Copy(io.MultiWriter(tmp, hasher), r)
	if err != nil {
		return "", 0, "", fmt.Errorf("write blob temp: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		return "", 0, "", fmt.Errorf("sync blob temp: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return "", 0, "", fmt.Errorf("close blob temp: %w", err)
	}

	sha = hex.EncodeToString(hasher.Sum(nil))
	key = KeyFor(sha)
	destination := filepath.Join(s.root, filepath.FromSlash(key))
	if err := os.MkdirAll(filepath.Dir(destination), 0o750); err != nil {
		return "", 0, "", fmt.Errorf("create blob shard: %w", err)
	}
	if err := os.Chmod(tmpName, 0o640); err != nil {
		return "", 0, "", fmt.Errorf("chmod blob temp: %w", err)
	}
	if err := os.Rename(tmpName, destination); err != nil {
		return "", 0, "", fmt.Errorf("commit blob: %w", err)
	}
	return sha, size, key, nil
}

// Open 打开存储键对应的内容。
func (s *Store) Open(key string) (io.ReadCloser, error) {
	if !keyPattern.MatchString(key) {
		return nil, ErrInvalidKey
	}
	return os.Open(filepath.Join(s.root, filepath.FromSlash(key)))
}

// KeyFor 由 SHA-256 十六进制摘要推导存储键。
func KeyFor(sha string) string {
	return sha[0:2] + "/" + sha[2:4] + "/" + sha
}
