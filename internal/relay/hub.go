// Package relay is a trusted, self-hosted Hub. It admits devices, distributes
// their public keys and never receives WireGuard private keys.
package relay

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"errors"
	"log/slog"
	"math/big"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

var enc = base64.RawURLEncoding

func validHost(addr string) bool {
	host, p, e := net.SplitHostPort(addr)
	port, numErr := strconv.ParseUint(p, 10, 16)
	return e == nil && host != "" && numErr == nil && port != 0 && !strings.ContainsAny(addr, "@/?#%\\ \t\r\n")
}
func pin(der []byte) string { v := sha256.Sum256(der); return enc.EncodeToString(v[:]) }

type Hub struct {
	mu          sync.Mutex
	path, admin string
	invitations []invitationRecord
	members     []registration
	seen        map[[32]byte]int64
	flushSeen   int64
	disconnect  func([32]byte)
	// Log records changes to the membership. It never receives credentials.
	Log *slog.Logger
	// Host and Pin are the address and certificate fingerprint in every
	// code this Hub issues.
	Host, Pin string
	TLS       *tls.Config
}

type config struct {
	Key, Cert   []byte
	Admin       string
	Group       string             `json:",omitempty"` // Read only for migration from permanent invitations.
	Invitations []invitationRecord `json:",omitempty"`
	Members     []registration     `json:",omitempty"`
	// Fields of the removed two-device mode. They grant nothing here and are
	// written back unchanged so that an older Hub can still use the file.
	Tokens  json.RawMessage `json:",omitempty"`
	Overlay json.RawMessage `json:",omitempty"`
}

// validate accepts files of older versions, which Load then completes.
func (cfg config) validate() error {
	if len(cfg.Key) != ed25519.PrivateKeySize {
		return errors.New("Hub 身份文件损坏")
	}
	cert, err := x509.ParseCertificate(cfg.Cert)
	if err != nil || !ed25519.PrivateKey(cfg.Key).Public().(ed25519.PublicKey).Equal(cert.PublicKey) {
		return errors.New("Hub 证书与身份文件不匹配")
	}
	// Never promote an old shared credential to an administrative one.
	if cfg.Group != "" && cfg.Group == cfg.Admin {
		return errors.New("旧组网密钥与其他凭据冲突")
	}
	if cfg.Admin != "" && !validSecret(cfg.Admin) {
		return errors.New("Hub 管理密钥无效")
	}
	return validateGroup(cfg)
}

// Load reads the Hub's identity, or creates it if the file does not exist.
func Load(path, host string) (*Hub, error) {
	if !validHost(host) {
		return nil, errors.New("请检查 Hub 地址，例如 hub.example.com:16004")
	}
	absolute, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	path = absolute
	if resolved, err := filepath.EvalSymlinks(path); err == nil {
		path = resolved
	} else if !os.IsNotExist(err) {
		return nil, err
	}
	lock, err := lockIdentity(path)
	if err != nil {
		return nil, err
	}
	defer lock.Close()
	var cfg config
	b, e := os.ReadFile(path)
	if os.IsNotExist(e) {
		pub, priv, e := ed25519.GenerateKey(rand.Reader)
		if e != nil {
			return nil, e
		}
		now := time.Now()
		tpl := &x509.Certificate{SerialNumber: big.NewInt(1), NotBefore: now.Add(-time.Hour), NotAfter: now.AddDate(5, 0, 0), KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
		cfg.Cert, e = x509.CreateCertificate(rand.Reader, tpl, tpl, pub, priv)
		if e != nil {
			return nil, e
		}
		cfg.Key = priv
	} else if e != nil {
		return nil, e
	} else if e = json.Unmarshal(b, &cfg); e != nil {
		return nil, e
	}
	if err := cfg.validate(); err != nil {
		return nil, err
	}
	migrate := cfg.Admin == "" || cfg.Group != ""
	cfg.Group = ""
	if cfg.Admin == "" {
		cfg.Admin = newSecret()
	}
	h := &Hub{
		Log: slog.New(slog.DiscardHandler), Host: host, Pin: pin(cfg.Cert), path: path, admin: cfg.Admin, invitations: cfg.Invitations, members: cfg.Members,
		TLS: &tls.Config{
			MinVersion:   tls.VersionTLS13,
			Certificates: []tls.Certificate{{Certificate: [][]byte{cfg.Cert}, PrivateKey: ed25519.PrivateKey(cfg.Key)}},
		},
	}
	if migrate {
		if err := storeIdentity(path, cfg); err != nil {
			return nil, err
		}
	}
	return h, nil
}

func (h *Hub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	switch {
	case r.URL.Path == groupPath:
		h.groupHTTP(w, r)
	case strings.HasPrefix(r.URL.Path, managePath):
		h.manageHTTP(w, r)
	default:
		http.Error(w, "denied", http.StatusForbidden)
	}
}
