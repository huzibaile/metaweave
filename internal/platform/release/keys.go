package release

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"encoding/pem"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// GeneratedKeys 描述一次密钥生成的结果。
type GeneratedKeys struct {
	KeyID          string
	PrivateKeyPath string
	PublicKeyPath  string
}

// KeyID 返回 Ed25519 原始公钥 SHA-256 的前 16 位十六进制字符。
func KeyID(pub ed25519.PublicKey) string {
	sum := sha256.Sum256(pub)
	return hex.EncodeToString(sum[:])[:16]
}

// GenerateKeyPair 在 outDir 生成 PEM 编码的 Ed25519 密钥对。
// 目录权限为 0700，私钥为 PKCS#8 0600，公钥为 PKIX 0644；已有文件绝不覆盖。
// repoRoot 非空时拒绝把任何密钥写进仓库工作树。
func GenerateKeyPair(outDir, repoRoot string) (*GeneratedKeys, error) {
	if strings.TrimSpace(outDir) == "" {
		return nil, fmt.Errorf("output directory for signing keys is required")
	}
	if strings.TrimSpace(repoRoot) != "" {
		inside, err := pathWithin(outDir, repoRoot)
		if err != nil {
			return nil, fmt.Errorf("resolve key output directory: %w", err)
		}
		if inside {
			return nil, fmt.Errorf("refusing to write signing keys inside repository %s; choose a directory outside the repository", repoRoot)
		}
	}
	if err := os.MkdirAll(outDir, 0o700); err != nil {
		return nil, fmt.Errorf("create key directory: %w", err)
	}
	info, err := os.Stat(outDir)
	if err != nil {
		return nil, fmt.Errorf("stat key directory: %w", err)
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("key output path %s is not a directory", outDir)
	}
	privPath := filepath.Join(outDir, "release-signing-key.pem")
	pubPath := filepath.Join(outDir, "release-signing-key.pub.pem")

	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, fmt.Errorf("generate Ed25519 key pair: %w", err)
	}
	privDER, err := x509.MarshalPKCS8PrivateKey(priv)
	if err != nil {
		return nil, fmt.Errorf("marshal private key: %w", err)
	}
	pubDER, err := x509.MarshalPKIXPublicKey(pub)
	if err != nil {
		return nil, fmt.Errorf("marshal public key: %w", err)
	}
	privPEM := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: privDER})
	pubPEM := pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: pubDER})

	privFile, err := os.OpenFile(privPath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return nil, fmt.Errorf("create private key %s (refusing to overwrite): %w", privPath, err)
	}
	if _, err := privFile.Write(privPEM); err != nil {
		privFile.Close()
		_ = os.Remove(privPath)
		return nil, fmt.Errorf("write private key: %w", err)
	}
	if err := privFile.Sync(); err != nil {
		privFile.Close()
		_ = os.Remove(privPath)
		return nil, fmt.Errorf("sync private key: %w", err)
	}
	if err := privFile.Close(); err != nil {
		_ = os.Remove(privPath)
		return nil, fmt.Errorf("close private key: %w", err)
	}
	// 显式 chmod，避免进程 umask 之外的环境意外放宽私钥权限。
	if err := os.Chmod(privPath, 0o600); err != nil {
		_ = os.Remove(privPath)
		return nil, fmt.Errorf("set private key permissions: %w", err)
	}
	pubFile, err := os.OpenFile(pubPath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		_ = os.Remove(privPath)
		return nil, fmt.Errorf("create public key %s (refusing to overwrite): %w", pubPath, err)
	}
	if _, err := pubFile.Write(pubPEM); err != nil {
		pubFile.Close()
		_ = os.Remove(pubPath)
		_ = os.Remove(privPath)
		return nil, fmt.Errorf("write public key: %w", err)
	}
	if err := pubFile.Close(); err != nil {
		_ = os.Remove(pubPath)
		_ = os.Remove(privPath)
		return nil, fmt.Errorf("close public key: %w", err)
	}
	return &GeneratedKeys{KeyID: KeyID(pub), PrivateKeyPath: privPath, PublicKeyPath: pubPath}, nil
}

// LoadPrivateKey 读取 PEM 私钥并强制检查文件权限必须是 0600。
func LoadPrivateKey(path string) (ed25519.PrivateKey, string, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, "", fmt.Errorf("stat signing key %s: %w", path, err)
	}
	if !info.Mode().IsRegular() {
		return nil, "", fmt.Errorf("signing key %s must be a regular file", path)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		return nil, "", fmt.Errorf("signing key %s has permissions %04o; must be 0600", path, perm)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, "", fmt.Errorf("read signing key %s: %w", path, err)
	}
	block, _ := pem.Decode(raw)
	if block == nil || block.Type != "PRIVATE KEY" {
		return nil, "", fmt.Errorf("signing key %s is not a PEM PKCS#8 private key", path)
	}
	parsed, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		return nil, "", fmt.Errorf("parse signing key %s: %w", path, err)
	}
	priv, ok := parsed.(ed25519.PrivateKey)
	if !ok || len(priv) != ed25519.PrivateKeySize {
		return nil, "", fmt.Errorf("signing key %s is not an Ed25519 private key", path)
	}
	pub, ok := priv.Public().(ed25519.PublicKey)
	if !ok || len(pub) != ed25519.PublicKeySize {
		return nil, "", fmt.Errorf("signing key %s has an invalid public part", path)
	}
	return priv, KeyID(pub), nil
}

// LoadPublicKeyFile 读取 PEM 编码的 Ed25519 公钥。
func LoadPublicKeyFile(path string) (ed25519.PublicKey, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read public key %s: %w", path, err)
	}
	block, _ := pem.Decode(raw)
	if block == nil || block.Type != "PUBLIC KEY" {
		return nil, fmt.Errorf("public key %s is not a PEM PKIX public key", path)
	}
	parsed, err := x509.ParsePKIXPublicKey(block.Bytes)
	if err != nil {
		return nil, fmt.Errorf("parse public key %s: %w", path, err)
	}
	pub, ok := parsed.(ed25519.PublicKey)
	if !ok || len(pub) != ed25519.PublicKeySize {
		return nil, fmt.Errorf("public key %s is not an Ed25519 public key", path)
	}
	return pub, nil
}

// TrustedKey 是一条受信公钥锚点。
type TrustedKey struct {
	KeyID     string
	PublicKey ed25519.PublicKey
	Source    string
}

// LoadTrustedKeys 从显式公钥文件和/或 keyring 目录加载受信公钥。
// 两者都为空是错误；keyring 只读取名称以 .pub.pem 或 .pub 结尾的普通文件。
func LoadTrustedKeys(publicKeyFile, keyringDir string) ([]TrustedKey, error) {
	publicKeyFile = strings.TrimSpace(publicKeyFile)
	keyringDir = strings.TrimSpace(keyringDir)
	if publicKeyFile == "" && keyringDir == "" {
		return nil, fmt.Errorf("no trusted public key provided: pass --public-key FILE and/or --keyring DIR")
	}
	seen := make(map[string]TrustedKey)
	add := func(path string) error {
		pub, err := LoadPublicKeyFile(path)
		if err != nil {
			return err
		}
		id := KeyID(pub)
		if _, ok := seen[id]; !ok {
			seen[id] = TrustedKey{KeyID: id, PublicKey: pub, Source: path}
		}
		return nil
	}
	if publicKeyFile != "" {
		if err := add(publicKeyFile); err != nil {
			return nil, err
		}
	}
	if keyringDir != "" {
		entries, err := os.ReadDir(keyringDir)
		if err != nil {
			return nil, fmt.Errorf("read keyring directory %s: %w", keyringDir, err)
		}
		found := 0
		for _, entry := range entries {
			name := entry.Name()
			if !strings.HasSuffix(name, ".pub.pem") && !strings.HasSuffix(name, ".pub") {
				continue
			}
			full := filepath.Join(keyringDir, name)
			info, err := os.Stat(full)
			if err != nil {
				return nil, fmt.Errorf("stat keyring entry %s: %w", full, err)
			}
			if !info.Mode().IsRegular() {
				continue
			}
			found++
			if err := add(full); err != nil {
				return nil, err
			}
		}
		if found == 0 {
			return nil, fmt.Errorf("keyring directory %s contains no *.pub.pem or *.pub public keys", keyringDir)
		}
	}
	keys := make([]TrustedKey, 0, len(seen))
	for _, key := range seen {
		keys = append(keys, key)
	}
	sort.Slice(keys, func(i, j int) bool { return keys[i].KeyID < keys[j].KeyID })
	if len(keys) == 0 {
		return nil, fmt.Errorf("no usable trusted public key found")
	}
	return keys, nil
}

// pathWithin 判断 path 是否位于 root 之内（含 root 本身），解析已有部分的符号链接。
func pathWithin(path, root string) (bool, error) {
	resolvedPath, err := resolvePathPrefix(path)
	if err != nil {
		return false, err
	}
	resolvedRoot, err := resolvePathPrefix(root)
	if err != nil {
		return false, err
	}
	rel, err := filepath.Rel(resolvedRoot, resolvedPath)
	if err != nil {
		return false, err
	}
	if rel == "." {
		return true, nil
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)), nil
}

// resolvePathPrefix 对存在的祖先解析符号链接，再拼回尚不存在的路径尾部。
func resolvePathPrefix(path string) (string, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	var suffix []string
	cur := abs
	for {
		if _, err := os.Lstat(cur); err == nil {
			resolved, err := filepath.EvalSymlinks(cur)
			if err != nil {
				return "", err
			}
			for i := len(suffix) - 1; i >= 0; i-- {
				resolved = filepath.Join(resolved, suffix[i])
			}
			return resolved, nil
		} else if !os.IsNotExist(err) {
			return "", err
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return abs, nil
		}
		suffix = append(suffix, filepath.Base(cur))
		cur = parent
	}
}
