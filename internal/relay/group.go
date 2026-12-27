package relay

import (
	"bytes"
	"context"
	"crypto/ecdh"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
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

const GroupPrefix = "xni1."
const groupPath = "/v1/group"
const maxMembers = 17 // Each device can have up to 16 peers.

type Member struct {
	Name    string
	Key     [32]byte
	Address netip.Addr
	Admin   bool `json:",omitempty"`
	// The invitation that admitted this device, so its issuer can recognize
	// an unexpected guest. An ID alone grants nothing.
	Invite string `json:",omitempty"`
}

type registration struct {
	Member
	TokenHash [32]byte
	LastSeen  int64 `json:",omitempty"`
}

type groupRequest struct {
	Key       [32]byte
	Name      string
	Invite    string
	AdminCode string `json:",omitempty"`
	Leave     bool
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
	if len(c.Invitations) > maxInvitations || len(c.Members) > maxMembers {
		return bad
	}
	for i, v := range c.Invitations {
		if !validID(v.ID, 16) || v.Remaining < 1 || v.Remaining >= maxMembers || v.Hash == [32]byte{} || slices.ContainsFunc(c.Invitations[:i], func(old invitationRecord) bool { return old.ID == v.ID || old.Hash == v.Hash }) {
			return bad
		}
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

var ErrDeviceRemoved = errors.New("本机已被移出网络，请使用新的邀请码重新加入")

var ErrGroupFull = errors.New("该 Hub 的 17 个设备位置已满")

// ErrJoinDenied means the Hub answered and did not register the device.
var ErrJoinDenied = errors.New("管理码无效或邀请已过期、撤销、用完，请核对凭据和 Hub 版本")

func (m Member) RemoveAction() string { return "remove-" + hex.EncodeToString(m.Key[:]) }

func (h *Hub) AttachRelay(server *http.Server) {
	h.disconnect = meshrelay.Attach(server, h.AllowRelay)
}

func parseGroup(code string) (credential, error) {
	code = strings.TrimSpace(code)
	if IsAdminCode(code) {
		return parseAdmin(code)
	}
	if strings.HasPrefix(code, "xnh1.") {
		return credential{}, errors.New("永久组网码已停用，请向管理员索取组网邀请码")
	}
	raw, ok := strings.CutPrefix(code, GroupPrefix)
	if ok && len(raw) <= 1600 {
		var c credential
		b, e := enc.DecodeString(raw)
		if e == nil && json.Unmarshal(b, &c) == nil && validHost(c.Host) && validSecret(c.Pin) && validSecret(c.Key) {
			return c, nil
		}
	}
	return credential{}, errors.New("请粘贴完整的 xni1. 组网邀请码或 xna1. 管理码")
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

// CodeHost returns the address and certificate fingerprint of a join code.
func CodeHost(code string) (host string, fingerprint []byte, err error) {
	c, err := parseGroup(code)
	if err != nil {
		return "", nil, err
	}
	fingerprint, err = enc.DecodeString(c.Pin)
	return c.Host, fingerprint, err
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
	now := time.Now().Unix()
	invites := activeInvitations(h.invitations, h.members, now)
	admin := req.AdminCode != ""
	if admin && (req.Invite != "" || req.Leave || !hmac.Equal([]byte(req.AdminCode), []byte(h.admin))) {
		deny()
		return
	}
	next := slices.Clone(h.members)
	i := slices.IndexFunc(next, func(m registration) bool { return m.Key == req.Key })
	var before Member
	if i >= 0 {
		before = next[i].Member
	}
	switch {
	case i < 0:
		if req.Leave || !validMember(req.Key, req.Name) {
			deny()
			return
		}
		var invite string
		if !admin {
			if invite = consumeInvitation(invites, req.Invite); invite == "" {
				if req.Invite != "" {
					h.Log.Warn("拒绝加入，邀请无效或已过期", "name", req.Name, "from", r.RemoteAddr)
				}
				deny()
				return
			}
		}
		if len(next) >= maxMembers {
			http.Error(w, "full", http.StatusConflict)
			return
		}
		addr := groupAddress(0)
		for slices.ContainsFunc(next, func(m registration) bool { return m.Address == addr }) {
			addr = addr.Next()
		}
		next = append(next, registration{Member: Member{Name: req.Name, Key: req.Key, Address: addr, Admin: admin, Invite: invite}, TokenHash: hash, LastSeen: now})
	case !hmac.Equal(hash[:], next[i].TokenHash[:]):
		deny()
		return
	case admin:
		next[i].Admin = true
	case req.Leave:
		next = slices.Delete(next, i, i+1)
	case req.Name != "" && req.Name != next[i].Name:
		if !validMember(req.Key, req.Name) {
			deny()
			return
		}
		next[i].Name = req.Name
	}
	// Batch timestamp-only writes, retain exact observations for live administration.
	if h.seen == nil {
		h.seen = make(map[[32]byte]int64)
	}
	if !req.Leave && i >= 0 {
		h.seen[req.Key] = now
	}
	if !slices.Equal(h.members, next) || now-h.flushSeen >= 60 {
		for j, m := range next {
			next[j].LastSeen = max(m.LastSeen, h.seen[m.Key])
		}
		if err := h.saveGroup(next, activeInvitations(invites, next, now), h.admin); err != nil {
			http.Error(w, "save failed", 500)
			return
		}
		h.flushSeen = now
		switch {
		case i < 0:
			m := next[len(next)-1]
			h.Log.Info("设备加入", "name", m.Name, "ip", m.Address, "admin", m.Admin, "invite", m.Invite)
		case req.Leave:
			h.Log.Info("设备退出", "name", before.Name, "ip", before.Address)
		case next[i].Name != before.Name:
			h.Log.Info("设备改名", "name", next[i].Name, "ip", before.Address, "before", before.Name)
		case next[i].Admin != before.Admin:
			h.Log.Info("设备成为管理员", "name", before.Name, "ip", before.Address)
		}
		if req.Leave {
			h.revoke(req.Key)
		}
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(h.roster())
}

func (h *Hub) revoke(key [32]byte) {
	delete(h.seen, key)
	if h.disconnect != nil {
		h.disconnect(key)
	}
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
			return nil, errors.New("凭据与本机 Hub 不匹配")
		}
		if IsAdminCode(invite) {
			q.AdminCode = c.Key
		} else {
			q.Invite = c.Key
		}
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
		return nil, ErrGroupFull
	case http.StatusForbidden:
		if invite == "" {
			return nil, ErrDeviceRemoved
		}
		return nil, ErrJoinDenied
	default:
		return nil, errors.New("Hub 暂时无法更新设备列表")
	}
	var members []Member
	b, err := io.ReadAll(io.LimitReader(res.Body, 16385))
	if err != nil || len(b) > 16384 || json.Unmarshal(b, &members) != nil || len(members) > maxMembers {
		return nil, errors.New("Hub 设备列表无效")
	}
	if IsAdminCode(invite) && !slices.ContainsFunc(members, func(m Member) bool { return m.Key == key && m.Admin }) {
		return nil, errors.New("Hub 未授予管理权限，请升级 Hub")
	}
	return members, nil
}

func ValidGroupCode(code string) bool {
	_, err := parseGroup(code)
	return err == nil
}

func IsAdminCode(code string) bool { return strings.HasPrefix(strings.TrimSpace(code), adminPrefix) }
