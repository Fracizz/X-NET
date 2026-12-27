package relay

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"
)

// Summary identifies a Hub without revealing any of its credentials.
type Summary struct {
	Pin     string
	Members int
}

func (s Summary) String() string {
	return fmt.Sprintf("%d 台设备，证书指纹 %s", s.Members, s.Pin)
}

func readIdentity(path string) ([]byte, config, error) {
	var cfg config
	f, err := os.Open(path)
	if err != nil {
		return nil, cfg, err
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, 1<<20+1))
	if err != nil {
		return nil, cfg, err
	}
	if len(raw) > 1<<20 || json.Unmarshal(raw, &cfg) != nil {
		return nil, cfg, errors.New("不是有效的 Hub 身份文件")
	}
	// Load would add these to an old file. A copy must not change anything,
	// so accept a file that only lacks them.
	return raw, cfg, cfg.validate()
}

// createIdentityFile never replaces a file, which may be the only copy.
func createIdentityFile(path string, raw []byte) error {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	_, err = f.Write(raw)
	if err = errors.Join(err, f.Sync(), f.Close()); err != nil {
		return errors.Join(err, os.Remove(path))
	}
	return nil
}

func resolveIdentity(path string) (string, error) {
	absolute, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	resolved, err := filepath.EvalSymlinks(absolute)
	if errors.Is(err, os.ErrNotExist) {
		return absolute, nil
	}
	return resolved, err
}

// Backup copies the identity at path to a new file. It is safe while the Hub
// is running.
func Backup(path, dest string) (Summary, error) {
	path, err := resolveIdentity(path)
	if err != nil {
		return Summary{}, err
	}
	if _, err = os.Stat(path); err != nil {
		return Summary{}, err // do not leave a lock file next to a mistyped path
	}
	lock, err := lockIdentity(path)
	if err != nil {
		return Summary{}, err
	}
	defer lock.Close()
	raw, cfg, err := readIdentity(path)
	if err != nil {
		return Summary{}, err
	}
	if err = createIdentityFile(dest, raw); err != nil {
		return Summary{}, fmt.Errorf("无法写入备份：%w", err)
	}
	return Summary{pin(cfg.Cert), len(cfg.Members)}, nil
}

// Restore puts a backup in place. A file already at path is kept under the
// returned name. A running Hub refuses further changes until it is restarted.
func Restore(path, source string) (s Summary, kept string, err error) {
	raw, cfg, err := readIdentity(source)
	if err != nil {
		return s, "", err
	}
	if path, err = resolveIdentity(path); err != nil {
		return s, "", err
	}
	lock, err := lockIdentity(path)
	if err != nil {
		return s, "", err
	}
	defer lock.Close()
	current, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return s, "", err
	}
	if err == nil {
		kept = path + ".before-restore-" + time.Now().Format("20060102-150405")
		if err = createIdentityFile(kept, current); err != nil {
			return s, "", fmt.Errorf("未能保留当前身份文件，未做更改：%w", err)
		}
	}
	tmp := path + ".restore"
	_ = os.Remove(tmp) // left by an interrupted restore; the lock is held
	if err = createIdentityFile(tmp, raw); err != nil {
		return s, kept, err
	}
	if err = os.Rename(tmp, path); err != nil {
		return s, kept, errors.Join(err, os.Remove(tmp))
	}
	return Summary{pin(cfg.Cert), len(cfg.Members)}, kept, nil
}
