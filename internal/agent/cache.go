package agent

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

const cliDigest = "943d6151803a2866810459ef18c8f48969688785773c3369a00657e8f9f9c268"

// Publish the executable and its license together. Concurrent invocations use
// the winning directory after verifying both files, never a partial executable.
func materialize(base string, binary, license []byte) (string, error) {
	if fmt.Sprintf("%x", sha256.Sum256(binary)) != cliDigest {
		return "", errors.New("内嵌 Agent CLI X 校验失败")
	}
	dir := filepath.Join(base, "X-Net-agent-cli-x-0.0.30-"+cliDigest[:12])
	files := map[string][]byte{"agent-cli-x.exe": binary, "LICENSE-agent-cli-x.txt": license}
	if _, err := os.Lstat(dir); errors.Is(err, os.ErrNotExist) {
		temp, err := os.MkdirTemp(base, "X-Net-agent-")
		if err != nil {
			return "", err
		}
		defer os.RemoveAll(temp)
		for name, data := range files {
			if err := os.WriteFile(filepath.Join(temp, name), data, 0600); err != nil {
				return "", err
			}
		}
		if err := os.Rename(temp, dir); err != nil {
			if _, statErr := os.Lstat(dir); statErr != nil {
				return "", err
			}
		}
	}
	info, err := os.Lstat(dir)
	if err != nil {
		return "", err
	}
	if !info.IsDir() {
		return "", fmt.Errorf("Agent CLI X 缓存目录无效：%s", dir)
	}
	for name, data := range files {
		path := filepath.Join(dir, name)
		info, err := os.Lstat(path)
		if err != nil {
			return "", err
		}
		if !info.Mode().IsRegular() || info.Size() != int64(len(data)) {
			return "", fmt.Errorf("Agent CLI X 缓存文件无效：%s", path)
		}
		contents, err := os.ReadFile(path)
		if err != nil {
			return "", err
		}
		if !bytes.Equal(contents, data) {
			return "", fmt.Errorf("Agent CLI X 缓存与内嵌版本不一致：%s", path)
		}
	}
	return filepath.Join(dir, "agent-cli-x.exe"), nil
}
