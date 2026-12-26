package relay

import (
	"bytes"
	"context"
	"crypto/ecdh"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/netip"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"x-net/internal/meshrelay"
)

const GroupPrefix = "xnh1."
const groupPath = "/v1/group"
const maxMembers = 17 // Each device can have up to 16 peers.

type Member struct {
	Name    string
	Key     [32]byte
	Address netip.Addr
}

type registration struct {
	Member
	TokenHash [32]byte
}

type groupRequest struct {
	Key    [32]byte
	Name   string
	Invite string
	Leave  bool
}

func validMember(key [32]byte, name string) bool {
	if !utf8.ValidString(name) || strings.TrimSpace(name) == "" || utf8.RuneCountInString(name) > 32 || strings.IndexFunc(name, unicode.IsControl) >= 0 || key[31]&128 != 0 {
		return false
	}
	pub, err := ecdh.X25519().NewPublicKey(key[:])
	if err != nil {
		return false
	}
	// Reject low-order keys before advertising a new member to the network.
	test, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		return false
	}
	secret, err := test.ECDH(pub)
	clear(secret)
	return err == nil
}

func groupAddress(i int) netip.Addr { return netip.AddrFrom4([4]byte{10, 89, 0, byte(i + 1)}) }

func validateGroup(c config) error {
	bad := errors.New("Hub 组网配置无效")
	if !validSecret(c.Group) || c.Group == c.Admin || slices.Contains(c.Tokens[:], c.Group) || len(c.Members) > maxMembers {
		return bad
	}
	for i, m := range c.Members {
		if !validMember(m.Key, m.Name) || m.TokenHash == [32]byte{} || m.Address.Compare(groupAddress(0)) < 0 || m.Address.Compare(groupAddress(maxMembers-1)) > 0 {
			return bad
		}
		for _, other := range c.Members[:i] {
			if m.Address == other.Address || m.Key == other.Key {
				return bad
			}
		}
	}
	return nil
}

func (h *Hub) GroupCode() string {
	b, _ := json.Marshal(credential{h.Codes[0].Host, h.Codes[0].Pin, h.group})
	return GroupPrefix + enc.EncodeToString(b)
}

func parseGroup(code string) (credential, error) {
	raw, ok := strings.CutPrefix(strings.TrimSpace(code), GroupPrefix)
	if ok && len(raw) <= 1600 {
		var c credential
		b, e := enc.DecodeString(raw)
		if e == nil && json.Unmarshal(b, &c) == nil && validHost(c.Host) && validSecret(c.Pin) && validSecret(c.Key) {
			return c, nil
		}
	}
	return credential{}, errors.New("请粘贴完整的 xnh1. Hub 组网码")
}

// DeviceCode is local to one device. A member never needs to save the invite.
func NewDeviceCode(invite string) (string, error) {
	c, err := parseGroup(invite)
	if err != nil {
		return "", err
	}
	pin, _ := enc.DecodeString(c.Pin)
	var token [32]byte
	rand.Read(token[:])
	return meshrelay.DeviceCode(c.Host, pin, token[:])
}

func (h *Hub) roster() []Member {
	out := make([]Member, len(h.members))
	for i, m := range h.members {
		out[i] = m.Member
	}
	return out
}

func (h *Hub) AllowRelay(key [32]byte, secret []byte) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	hash := sha256.Sum256(secret)
	return slices.ContainsFunc(h.members, func(m registration) bool { return m.Key == key && hmac.Equal(m.TokenHash[:], hash[:]) })
}

func (h *Hub) groupHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	_ = http.NewResponseController(w).SetReadDeadline(time.Now().Add(5 * time.Second))
	_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(6 * time.Second))
	deny := func() { http.Error(w, "denied", http.StatusForbidden) }
	raw, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if r.TLS == nil || r.Method != http.MethodPost || r.URL.RawQuery != "" || len(r.Header.Values("Origin")) != 0 || len(r.Header.Values("Authorization")) != 1 || !ok || !validSecret(raw) || r.ContentLength <= 0 || r.ContentLength > 2048 {
		deny()
		return
	}
	b, e := io.ReadAll(http.MaxBytesReader(w, r.Body, 2048))
	var req groupRequest
	if e != nil || json.Unmarshal(b, &req) != nil {
		deny()
		return
	}
	token, _ := enc.DecodeString(raw)
	hash := sha256.Sum256(token)
	h.mu.Lock()
	defer h.mu.Unlock()
	next := slices.Clone(h.members)
	i := slices.IndexFunc(next, func(m registration) bool { return m.Key == req.Key })
	switch {
	case i < 0:
		if req.Leave || !hmac.Equal([]byte(req.Invite), []byte(h.group)) || !validMember(req.Key, req.Name) {
			deny()
			return
		}
		if len(next) >= maxMembers {
			http.Error(w, "full", http.StatusConflict)
			return
		}
		addr := groupAddress(0)
		for slices.ContainsFunc(next, func(m registration) bool { return m.Address == addr }) {
			addr = addr.Next()
		}
		next = append(next, registration{Member{req.Name, req.Key, addr}, hash})
	case !hmac.Equal(hash[:], next[i].TokenHash[:]):
		deny()
		return
	case req.Leave:
		next = slices.Delete(next, i, i+1)
	case req.Name != "" && req.Name != next[i].Name:
		if !validMember(req.Key, req.Name) {
			deny()
			return
		}
		next[i].Name = req.Name
	}
	if !slices.Equal(h.members, next) {
		if err := h.persist(func(c *config) { c.Members = next }); err != nil {
			http.Error(w, "save failed", 500)
			return
		}
		h.members = next
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(h.roster())
}

func SyncGroup(ctx context.Context, device string, key [32]byte, name, invite string, leave bool) ([]Member, error) {
	host, pin, token, err := meshrelay.DeviceCredentials(device)
	if err != nil {
		return nil, err
	}
	q := groupRequest{Key: key, Name: name, Leave: leave}
	if invite != "" {
		c, e := parseGroup(invite)
		if e != nil || c.Host != host || c.Pin != enc.EncodeToString(pin) {
			return nil, errors.New("组网码与本机 Hub 不匹配")
		}
		q.Invite = c.Key
	}
	ctx, cancel := context.WithTimeout(ctx, 7*time.Second)
	defer cancel()
	body, _ := json.Marshal(q)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://"+host+groupPath, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+enc.EncodeToString(token))
	tr := http.Transport{TLSClientConfig: pinnedTLS(enc.EncodeToString(pin)), DisableKeepAlives: true, DisableCompression: true, MaxResponseHeaderBytes: 8192}
	res, err := tr.RoundTrip(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	switch res.StatusCode {
	case http.StatusOK:
	case http.StatusConflict:
		return nil, errors.New("该 Hub 的 17 个设备位置已满")
	case http.StatusForbidden:
		return nil, errors.New("组网凭据无效，请核对组网码和 Hub 版本")
	default:
		return nil, errors.New("Hub 暂时无法更新设备列表")
	}
	var members []Member
	b, err := io.ReadAll(io.LimitReader(res.Body, 16385))
	if err != nil || len(b) > 16384 || json.Unmarshal(b, &members) != nil || len(members) > maxMembers {
		return nil, errors.New("Hub 设备列表无效")
	}
	return members, nil
}

func ValidGroupCode(code string) bool {
	_, err := parseGroup(code)
	return err == nil
}
