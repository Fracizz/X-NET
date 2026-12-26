// Package meshrelay offers an optional TCP/TLS path for WireGuard packets.
// The shared relay credential controls bandwidth access only. Public keys
// used for routing are claims, not proof of identity. WireGuard peers must
// independently authenticate every packet they receive from the relay.
package meshrelay

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"math/big"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"
)

const protocol = "x-net-relay/1"
const prefix = "xnr1."

type credential struct {
	Host        string
	Pin, Secret []byte
}

type identity struct {
	Cert, Seed, Secret []byte
}

func validHost(addr string) bool {
	host, p, err := net.SplitHostPort(addr)
	port, e := strconv.ParseUint(p, 10, 16)
	if err != nil || host == "" || len(host) > 253 || e != nil || port == 0 {
		return false
	}
	if ip, err := netip.ParseAddr(host); err == nil {
		return ip.Zone() == "" && !ip.IsUnspecified() && !ip.IsMulticast()
	}
	for _, label := range strings.Split(strings.TrimSuffix(host, "."), ".") {
		if label == "" || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return false
		}
		for _, ch := range label {
			if !(ch >= 'a' && ch <= 'z' || ch >= 'A' && ch <= 'Z' || ch >= '0' && ch <= '9' || ch == '-') {
				return false
			}
		}
	}
	return true
}

func (id identity) code(host string) string {
	pin := sha256.Sum256(id.Cert)
	b, _ := json.Marshal(credential{host, pin[:], id.Secret})
	return prefix + base64.RawURLEncoding.EncodeToString(b)
}

func parse(code string) (credential, error) {
	bad := errors.New("请使用 xnr1. 开头的有效 X-Net 中继码")
	raw, ok := strings.CutPrefix(strings.TrimSpace(code), prefix)
	if !ok || len(raw) > 1024 {
		return credential{}, bad
	}
	b, e := base64.RawURLEncoding.Strict().DecodeString(raw)
	var c credential
	if e != nil || json.Unmarshal(b, &c) != nil || !validHost(c.Host) || len(c.Pin) != 32 || len(c.Secret) != 32 {
		return credential{}, bad
	}
	return c, nil
}

// Validate parses the code locally and returns only the public endpoint.
func Validate(code string) (string, error) {
	c, err := parse(code)
	return c.Host, err
}

func newIdentity() (identity, error) {
	id := identity{Seed: make([]byte, ed25519.SeedSize), Secret: make([]byte, 32)}
	rand.Read(id.Seed)
	rand.Read(id.Secret)
	key := ed25519.NewKeyFromSeed(id.Seed)
	now := time.Now()
	cert := &x509.Certificate{
		SerialNumber: big.NewInt(1), NotBefore: now.Add(-time.Hour), NotAfter: now.AddDate(5, 0, 0),
		KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	var err error
	id.Cert, err = x509.CreateCertificate(rand.Reader, cert, cert, key.Public(), key)
	return id, err
}

// Publish a complete file without replacing another invocation's identity.
func createIdentity(path string) error {
	id, err := newIdentity()
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".x-net-relay-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	err = json.NewEncoder(tmp).Encode(id)
	err = errors.Join(err, tmp.Sync(), tmp.Close())
	if err != nil {
		return err
	}
	if err = os.Link(tmp.Name(), path); errors.Is(err, os.ErrExist) {
		return nil
	}
	return err
}

func loadIdentity(path string) (identity, error) {
	var id identity
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		if err = createIdentity(path); err != nil {
			return id, err
		}
		info, err = os.Lstat(path)
	}
	if err != nil {
		return id, err
	}
	if !info.Mode().IsRegular() || info.Size() > 16384 || runtime.GOOS != "windows" && info.Mode().Perm()&0077 != 0 {
		return id, errors.New("中继身份须为独立私有文件，Linux 权限应为 0600")
	}
	f, err := os.Open(path)
	if err != nil {
		return id, err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, 16385))
	if err != nil {
		return id, err
	}
	bad := errors.New("中继身份文件无效或证书已过期，请检查身份文件")
	if len(b) > 16384 || json.Unmarshal(b, &id) != nil || len(id.Seed) != ed25519.SeedSize || len(id.Secret) != 32 {
		return identity{}, bad
	}
	cert, err := x509.ParseCertificate(id.Cert)
	if err != nil || time.Now().Before(cert.NotBefore) || time.Now().After(cert.NotAfter) {
		return identity{}, bad
	}
	pub, ok := cert.PublicKey.(ed25519.PublicKey)
	if !ok || !pub.Equal(ed25519.NewKeyFromSeed(id.Seed).Public()) {
		return identity{}, bad
	}
	return id, nil
}

func (id identity) serverTLS() *tls.Config {
	return &tls.Config{
		MinVersion: tls.VersionTLS13, NextProtos: []string{protocol},
		Certificates: []tls.Certificate{{Certificate: [][]byte{id.Cert}, PrivateKey: ed25519.NewKeyFromSeed(id.Seed)}},
	}
}

func (c credential) clientTLS() *tls.Config {
	return &tls.Config{
		MinVersion: tls.VersionTLS13, NextProtos: []string{protocol},
		// Pinned self-signed leaf instead of the system CA pool. The shared
		// credential is sent only after this callback has accepted the peer.
		InsecureSkipVerify: true,
		VerifyConnection: func(cs tls.ConnectionState) error {
			bad := errors.New("中继证书指纹、有效期或协议不匹配")
			if cs.NegotiatedProtocol != protocol || len(cs.PeerCertificates) != 1 {
				return bad
			}
			leaf := cs.PeerCertificates[0]
			fp := sha256.Sum256(leaf.Raw)
			if !bytes.Equal(fp[:], c.Pin) || time.Now().Before(leaf.NotBefore) || time.Now().After(leaf.NotAfter) {
				return bad
			}
			return nil
		},
	}
}

// DeviceCode carries one Hub member's relay credential, never the group code.
func DeviceCode(host string, pin, secret []byte) (string, error) {
	b, _ := json.Marshal(credential{host, pin, secret})
	code := prefix + base64.RawURLEncoding.EncodeToString(b)
	_, err := Validate(code)
	return code, err
}

func DeviceCredentials(code string) (host string, pin, secret []byte, err error) {
	c, err := parse(code)
	return c.Host, c.Pin, c.Secret, err
}
