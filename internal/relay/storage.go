package relay

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
)

func newSecret() string {
	var b [32]byte
	rand.Read(b[:])
	return enc.EncodeToString(b[:])
}

func validSecret(s string) bool {
	b, err := enc.DecodeString(s)
	return err == nil && len(b) == 32 && enc.EncodeToString(b) == s
}

// Lock a stable sibling, not the inode that atomic replacement changes.
// Closing the handle releases the lock, including after a process crash.
func lockIdentity(path string) (*os.File, error) {
	lock, err := os.OpenFile(path+".lock", os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	if err = exclusive(lock); err != nil {
		lock.Close()
		return nil, err
	}
	return lock, nil
}

// The caller holds the identity lock. Never truncate the only copy of the key.
func storeIdentity(path string, cfg config) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".xnet-identity-*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	defer os.Remove(tmp)
	if err = json.NewEncoder(f).Encode(cfg); err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err != nil || closeErr != nil {
		return errors.Join(err, closeErr)
	}
	return os.Rename(tmp, path)
}

// Caller holds h.mu. Refuse to overwrite credentials changed by another
// process, e.g. when two Hub instances accidentally share the same file.
func (h *Hub) persistRotation(slot int, token string) error {
	return h.persist(func(cfg *config) { cfg.Tokens[slot] = token })
}

func (h *Hub) persist(change func(*config)) error {
	lock, err := lockIdentity(h.path)
	if err != nil {
		return err
	}
	defer lock.Close()
	raw, err := os.ReadFile(h.path)
	if err != nil {
		return err
	}
	cfg := config{Overlay: defaultNetwork}
	if json.Unmarshal(raw, &cfg) != nil || cfg.Admin != h.admin || pin(cfg.Cert) != h.Codes[0].Pin || cfg.Overlay != h.Codes[0].Overlay || cfg.Tokens != h.tokens || cfg.Group != "" || !slices.Equal(cfg.Invitations, h.invitations) || !slices.Equal(cfg.Members, h.members) {
		return errors.New("Hub 身份文件已变更")
	}
	change(&cfg)
	return storeIdentity(h.path, cfg)
}
