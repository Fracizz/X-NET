// Package relay pairs exactly two authenticated WebSocket sessions.
// A trusted, self-hosted Hub distributes public keys. It never receives WG private keys.
package relay

import (
	"context"
	"crypto/ed25519"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"net"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gorilla/websocket"
)

const DefaultOverlay = "10.88.0.0/30"
const pairHeader = "X-Net-Pair"

var ErrInviteRevoked = errors.New("邀请码已失效")
var defaultNetwork = netip.MustParsePrefix(DefaultOverlay)
var enc = base64.RawURLEncoding

func validOverlay(p netip.Prefix) bool {
	return p.Bits() == 30 && p.Addr().Is4() && p.Addr().IsPrivate() && p == p.Masked()
}

type Invite struct {
	Host, Pin, Token string
	Slot             int
	Overlay          netip.Prefix
}

func (i Invite) Address() netip.Addr {
	if !validOverlay(i.Overlay) || (i.Slot != 0 && i.Slot != 1) {
		return netip.Addr{}
	}
	a := i.Overlay.Addr().Next()
	if i.Slot == 1 {
		return a.Next()
	}
	return a
}

func (i Invite) PeerAddress() netip.Addr {
	i.Slot = 1 - i.Slot
	return i.Address()
}

func (i Invite) String() string {
	b, _ := json.Marshal(i)
	return "xn1." + enc.EncodeToString(b)
}
func Parse(s string) (Invite, error) {
	i := Invite{Slot: -1}
	bad := errors.New("请使用 X-Net Hub 生成的完整邀请码")
	legacy := strings.HasPrefix(s, "qn1.")
	if (!legacy && !strings.HasPrefix(s, "xn1.")) || len(s) > 1600 {
		return i, bad
	}
	b, e := enc.DecodeString(s[4:])
	if e != nil || json.Unmarshal(b, &i) != nil {
		return i, bad
	}
	if legacy {
		if i.Overlay.IsValid() && i.Overlay != defaultNetwork {
			return i, bad
		}
		i.Overlay = defaultNetwork
	}
	if !validOverlay(i.Overlay) {
		return i, bad
	}
	if !validHost(i.Host) || i.Slot < 0 || i.Slot > 1 {
		return i, bad
	}
	for _, s := range []string{i.Pin, i.Token} {
		if !validSecret(s) {
			return i, bad
		}
	}
	return i, nil
}
func validHost(addr string) bool {
	host, p, e := net.SplitHostPort(addr)
	port, numErr := strconv.ParseUint(p, 10, 16)
	return e == nil && host != "" && numErr == nil && port != 0 && !strings.ContainsAny(addr, "@/?#%\\ \t\r\n")
}
func pin(der []byte) string { v := sha256.Sum256(der); return enc.EncodeToString(v[:]) }

type Hello struct {
	Direct    bool `json:",omitempty"`
	VirtualIP bool `json:",omitempty"`
	Name      string
	Key       [32]byte
	Shared    []netip.Prefix
}
type Hub struct {
	mu          sync.Mutex
	clients     [2]*client
	path, admin string
	tokens      [2]string
	invitations []invitationRecord
	members     []registration
	seen        map[[32]byte]int64
	flushSeen   int64
	disconnect  func([32]byte)
	// Codes is the immutable startup snapshot for the local -codes command.
	// Live credentials are held separately under mu and may be rotated.
	Codes [2]Invite
	TLS   *tls.Config
}
type client struct {
	c       *websocket.Conn
	hello   []byte
	info    SlotStatus
	tx, rx  atomic.Uint64
	revoked atomic.Bool
	mu      sync.Mutex
}

func (c *client) write(t int, b []byte) error {
	return c.writeFrom(nil, t, b)
}

func (c *client) writeFrom(source *client, t int, b []byte) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	// Rotation sends "offline" under this same write lock. An old frame
	// queued behind that notification must not enter the new session.
	if source != nil && source.revoked.Load() {
		return net.ErrClosed
	}
	c.c.SetWriteDeadline(time.Now().Add(5 * time.Second))
	err := c.c.WriteMessage(t, b)
	if err != nil {
		c.c.Close()
	}
	return err
}

type config struct {
	Key, Cert   []byte
	Tokens      [2]string
	Admin       string
	Group       string             `json:",omitempty"` // Read only for migration from permanent invitations.
	Invitations []invitationRecord `json:",omitempty"`
	Members     []registration     `json:",omitempty"`
	Overlay     netip.Prefix
}

func Load(path, host string) (*Hub, error) {
	return LoadNetwork(path, host, "")
}

// LoadNetwork pins each pair of credentials to one network. Old files lack
// Overlay and must keep their original network even when a flag is supplied.
func LoadNetwork(path, host, overlay string) (*Hub, error) {
	requested := defaultNetwork
	if overlay != "" {
		p, err := netip.ParsePrefix(overlay)
		if err != nil || !validOverlay(p) {
			return nil, errors.New("虚拟网段必须是对齐的 IPv4 私网 /30，例如 10.88.0.0/30")
		}
		requested = p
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
	cfg := config{Overlay: defaultNetwork}
	b, e := os.ReadFile(path)
	if os.IsNotExist(e) {
		cfg.Overlay = requested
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
		for j := range cfg.Tokens {
			cfg.Tokens[j] = newSecret()
		}
	} else if e != nil {
		return nil, e
	} else if e = json.Unmarshal(b, &cfg); e != nil {
		return nil, e
	}
	if !validOverlay(cfg.Overlay) {
		return nil, errors.New("Hub 身份文件中的虚拟网段无效")
	}
	if overlay != "" && cfg.Overlay != requested {
		return nil, fmt.Errorf("已有 Hub 的虚拟网段是 %s，请使用原网段或新建身份文件", cfg.Overlay)
	}
	if len(cfg.Key) != ed25519.PrivateKeySize || cfg.Tokens[0] == cfg.Tokens[1] {
		return nil, errors.New("Hub 身份文件损坏")
	}
	cert, err := x509.ParseCertificate(cfg.Cert)
	if err != nil || !ed25519.PrivateKey(cfg.Key).Public().(ed25519.PublicKey).Equal(cert.PublicKey) {
		return nil, errors.New("Hub 证书与身份文件不匹配")
	}
	// Never promote an old shared credential to an administrative one.
	if cfg.Group != "" && (cfg.Group == cfg.Admin || cfg.Group == cfg.Tokens[0] || cfg.Group == cfg.Tokens[1]) {
		return nil, errors.New("旧组网密钥与其他凭据冲突")
	}
	migrate := cfg.Admin == "" || cfg.Group != ""
	cfg.Group = ""
	if err := validateGroup(cfg); err != nil {
		return nil, err
	}
	if cfg.Admin == "" {
		cfg.Admin = newSecret()
	}
	if !validSecret(cfg.Admin) || cfg.Admin == cfg.Tokens[0] || cfg.Admin == cfg.Tokens[1] {
		return nil, errors.New("Hub 管理密钥无效")
	}
	h := &Hub{
		path: path, admin: cfg.Admin, tokens: cfg.Tokens, invitations: cfg.Invitations, members: cfg.Members,
		TLS: &tls.Config{
			MinVersion:   tls.VersionTLS13,
			Certificates: []tls.Certificate{{Certificate: [][]byte{cfg.Cert}, PrivateKey: ed25519.PrivateKey(cfg.Key)}},
		},
	}
	for j := range h.Codes {
		h.Codes[j] = Invite{Host: host, Pin: pin(cfg.Cert), Token: cfg.Tokens[j], Slot: j, Overlay: cfg.Overlay}
		if _, err := Parse(h.Codes[j].String()); err != nil {
			return nil, fmt.Errorf("请检查 Hub 地址和身份文件: %w", err)
		}
	}
	if migrate {
		if err := storeIdentity(path, cfg); err != nil {
			return nil, err
		}
	}
	return h, nil
}
func (i Invite) pair() string {
	return strconv.Itoa(i.Slot) + "@" + i.Overlay.String()
}

// Validate both directions of the upgrade. Legacy peers omit this header
// and only understand the original fixed pair of virtual addresses.
func (i Invite) matches(headers http.Header) bool {
	values := headers.Values(pairHeader)
	if len(values) == 0 {
		return i.Overlay == defaultNetwork
	}
	return len(values) == 1 && values[0] == i.pair()
}

func (h *Hub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == groupPath {
		h.groupHTTP(w, r)
		return
	}
	if strings.HasPrefix(r.URL.Path, managePath) {
		h.manageHTTP(w, r)
		return
	}
	if r.URL.Path != "/v1/link" || r.Method != http.MethodGet || r.Header.Get("Origin") != "" || len(r.Header.Values("Authorization")) != 1 {
		http.Error(w, "denied", 403)
		return
	}
	slot := -1
	auth := []byte(r.Header.Get("Authorization"))
	h.mu.Lock()
	for j, token := range h.tokens {
		if hmac.Equal(auth, []byte("Bearer "+token)) {
			slot = j
		}
	}
	h.mu.Unlock()
	if slot < 0 || !h.Codes[slot].matches(r.Header) {
		http.Error(w, "denied", 403)
		return
	}
	up := websocket.Upgrader{HandshakeTimeout: 5 * time.Second}
	ws, e := up.Upgrade(w, r, http.Header{pairHeader: {h.Codes[slot].pair()}})
	if e != nil {
		return
	}
	defer ws.Close()
	ws.SetReadLimit(4096)
	ws.SetReadDeadline(time.Now().Add(8 * time.Second))
	t, b, e := ws.ReadMessage()
	var hello Hello
	if e != nil || t != websocket.TextMessage || json.Unmarshal(b, &hello) != nil || len(hello.Name) > 128 || len(hello.Shared) > 32 {
		return
	}
	for _, shared := range hello.Shared {
		if !shared.IsValid() || h.Codes[slot].Overlay.Overlaps(shared) {
			return
		}
	}
	c := &client{c: ws, hello: b, info: SlotStatus{
		Name: hello.Name, VirtualIP: hello.VirtualIP, Shared: make([]string, 0, len(hello.Shared)),
		Online: true, Since: time.Now().Unix(),
	}}
	for _, p := range hello.Shared {
		c.info.Shared = append(c.info.Shared, p.String())
	}
	h.mu.Lock()
	// Rotation may have completed while the upgraded connection waited
	// for its first frame. Never activate a revoked credential.
	if !hmac.Equal(auth, []byte("Bearer "+h.tokens[slot])) {
		h.mu.Unlock()
		return
	}
	if h.clients[slot] != nil {
		h.mu.Unlock()
		c.write(1, []byte("busy"))
		return
	}
	h.clients[slot] = c
	c.write(1, []byte("ok"))
	if p := h.clients[1-slot]; p != nil {
		c.write(1, p.hello)
		p.write(1, b)
	}
	h.mu.Unlock()
	defer func() {
		h.mu.Lock()
		defer h.mu.Unlock()
		if h.clients[slot] != c {
			return
		}
		h.clients[slot] = nil
		if p := h.clients[1-slot]; p != nil {
			p.write(1, []byte("offline"))
		}
	}()
	for {
		ws.SetReadDeadline(time.Now().Add(35 * time.Second))
		t, b, e = ws.ReadMessage()
		if e != nil {
			return
		}
		if t == 1 && string(b) == "tick" {
			if c.write(1, []byte("pong")) != nil {
				return
			}
			continue
		}
		if t != 2 || len(b) > 1500 {
			return
		}
		h.mu.Lock()
		if h.clients[slot] != c {
			h.mu.Unlock()
			return
		}
		p := h.clients[1-slot]
		h.mu.Unlock()
		if p != nil && p.writeFrom(c, websocket.BinaryMessage, b) == nil {
			c.tx.Add(uint64(len(b)))
			p.rx.Add(uint64(len(b)))
		}
	}
}

type Session struct{ *client }

// HubIP is the actual connected address, including when the invite uses DNS.
func (s Session) HubIP() netip.Addr {
	if addr, ok := s.c.RemoteAddr().(*net.TCPAddr); ok {
		return addr.AddrPort().Addr().Unmap()
	}
	return netip.Addr{}
}

func (s Session) Send(b []byte) error { return s.write(2, b) }
func (s Session) Read() (int, []byte, error) {
	s.c.SetReadDeadline(time.Now().Add(35 * time.Second))
	return s.c.ReadMessage()
}
func Dial(ctx context.Context, i Invite, hello Hello) (Session, error) {
	if !i.Address().IsValid() {
		return Session{}, errors.New("邀请码的虚拟网段或设备位置无效")
	}
	d := websocket.Dialer{HandshakeTimeout: 8 * time.Second, TLSClientConfig: pinnedTLS(i.Pin)}
	ws, res, err := d.DialContext(ctx, "wss://"+i.Host+"/v1/link", http.Header{"Authorization": {"Bearer " + i.Token}, pairHeader: {i.pair()}})
	if err != nil {
		if res != nil && res.StatusCode == 403 {
			return Session{}, ErrInviteRevoked
		}
		return Session{}, err
	}
	if !i.matches(res.Header) {
		ws.Close()
		return Session{}, errors.New("Hub 返回的虚拟网段或设备位置与邀请码不一致")
	}
	ws.SetReadLimit(4096)
	s := Session{&client{c: ws}}
	go func() {
		tick := time.NewTicker(10 * time.Second)
		defer tick.Stop()
		defer ws.Close()
		for {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
				if s.write(1, []byte("tick")) != nil {
					return
				}
			}
		}
	}()
	b, _ := json.Marshal(hello)
	if err = s.write(1, b); err != nil {
		return Session{}, err
	}
	return s, nil
}
