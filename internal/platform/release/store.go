package release

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
)

// Store 是本地发布仓库目录，保存不可变制品、环境提升记录、yank 记录和被拒扫描报告。
type Store struct {
	Dir string
}

// NewStore 将目录规范化为绝对路径；目录可以尚不存在。
func NewStore(dir string) (*Store, error) {
	if dir == "" {
		return nil, fmt.Errorf("release store directory is required")
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return nil, fmt.Errorf("resolve release store directory: %w", err)
	}
	return &Store{Dir: abs}, nil
}

// DefaultStoreDir 返回仓库内已被 git 忽略的默认发布仓库目录。
func DefaultStoreDir(repoRoot string) string {
	return filepath.Join(repoRoot, ".tmp", "releases")
}

// ArtifactsDir 返回不可变制品目录。
func (s *Store) ArtifactsDir() string {
	return filepath.Join(s.Dir, "artifacts")
}

// ArtifactDir 返回某版本的制品目录。
func (s *Store) ArtifactDir(version string) string {
	return filepath.Join(s.ArtifactsDir(), version)
}

// PromotionsDir 返回环境提升记录目录。
func (s *Store) PromotionsDir() string {
	return filepath.Join(s.Dir, "promotions")
}

// PromotionPath 返回某环境的状态文件路径。
func (s *Store) PromotionPath(env string) string {
	return filepath.Join(s.PromotionsDir(), env+".json")
}

// YankedPath 返回 yank 记录文件路径。
func (s *Store) YankedPath() string {
	return filepath.Join(s.Dir, "yanked.json")
}

// RejectedDir 返回被拒扫描诊断报告目录。
func (s *Store) RejectedDir() string {
	return filepath.Join(s.Dir, "rejected")
}

// Lock 获取发布仓库的独占文件锁，返回的释放函数必须调用。
func (s *Store) Lock() (func(), error) {
	if err := os.MkdirAll(s.Dir, 0o755); err != nil {
		return nil, fmt.Errorf("create release store %s: %w", s.Dir, err)
	}
	lockPath := filepath.Join(s.Dir, ".lock")
	file, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, fmt.Errorf("open release store lock: %w", err)
	}
	if err := syscall.Flock(int(file.Fd()), syscall.LOCK_EX); err != nil {
		file.Close()
		return nil, fmt.Errorf("lock release store: %w", err)
	}
	return func() {
		_ = syscall.Flock(int(file.Fd()), syscall.LOCK_UN)
		_ = file.Close()
	}, nil
}

// WriteRejectedScanReport 原子写入被门禁拒绝的扫描诊断报告，返回其路径。
func (s *Store) WriteRejectedScanReport(version string, data []byte) (string, error) {
	path := filepath.Join(s.RejectedDir(), version+"-scan-report.json")
	if err := atomicWriteFile(path, data, 0o644); err != nil {
		return "", err
	}
	return path, nil
}

// marshalJSONIndent 输出两空格缩进、不转义 HTML、以换行结尾的确定性 JSON。
func marshalJSONIndent(value any) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetIndent("", "  ")
	enc.SetEscapeHTML(false)
	if err := enc.Encode(value); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// atomicWriteFile 通过同目录临时文件、fsync 与 rename 原子替换目标文件。
func atomicWriteFile(path string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("create directory %s: %w", dir, err)
	}
	tmp, err := os.CreateTemp(dir, "."+filepath.Base(path)+".tmp-*")
	if err != nil {
		return fmt.Errorf("create temporary file for %s: %w", path, err)
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return fmt.Errorf("write temporary file for %s: %w", path, err)
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return fmt.Errorf("sync temporary file for %s: %w", path, err)
	}
	if err := tmp.Chmod(perm); err != nil {
		tmp.Close()
		return fmt.Errorf("chmod temporary file for %s: %w", path, err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("close temporary file for %s: %w", path, err)
	}
	if err := os.Rename(tmpName, path); err != nil {
		return fmt.Errorf("rename temporary file to %s: %w", path, err)
	}
	cleanup = false
	// 目录 fsync 在部分文件系统（例如 macOS）可能不支持，尽力而为。
	syncDirBestEffort(dir)
	return nil
}

// syncDirBestEffort 尽力同步目录项；失败不影响已经完成的原子替换。
func syncDirBestEffort(dir string) {
	file, err := os.Open(dir)
	if err != nil {
		return
	}
	defer file.Close()
	_ = file.Sync()
}
