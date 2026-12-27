package relay

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"slices"
	"strings"
	"time"

	"x-net/internal/meshrelay"

	"github.com/gorilla/websocket"
)

const managePath = "/v1/manage/"
const adminPrefix = "xna1."

type Management struct {
	Host            string
	Overlay         string
	Slots           [2]SlotStatus
	Invitations     []Invitation     `json:",omitempty"`
	TimedEnrollment bool             `json:",omitempty"`
	GroupAdmin      bool             `json:",omitempty"`
	LastSeen        map[string]int64 `json:",omitempty"`
	GroupEnabled    bool             `json:",omitempty"`
	Members         []Member         `json:",omitempty"`
	Invite          string           `json:",omitempty"`
	// Promotion is set by Hubs that can grant the role to a member and
	// report which invitation admitted it.
	Promotion bool `json:",omitempty"`
}

// The counters measure successfully relayed WireGuard datagrams in the
// current session. Since is the Unix timestamp in seconds, zero if offline.
type SlotStatus struct {
	Slot      string
	Address   string
	Online    bool
	Name      string
	Shared    []string
	VirtualIP bool
	Since     int64
	TxBytes   uint64
	RxBytes   uint64
}

type credential struct{ Host, Pin, Key string }

func (h *Hub) AdminCode() string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.adminCode()
}
func (h *Hub) adminCode() string {
	b, _ := json.Marshal(credential{h.Codes[0].Host, h.Codes[0].Pin, h.admin})
	return adminPrefix + enc.EncodeToString(b)
}

func parseAdmin(code string) (credential, error) {
	var c credential
	bad := errors.New("请使用 X-Net Hub 的独立管理码")
	if len(code) > 1600 || !strings.HasPrefix(code, adminPrefix) {
		return c, bad
	}
	b, err := enc.DecodeString(code[len(adminPrefix):])
	if err != nil || json.Unmarshal(b, &c) != nil || !validHost(c.Host) || !validSecret(c.Key) || !validSecret(c.Pin) {
		return credential{}, bad
	}
	return c, nil
}

// Pin a single self-signed certificate before sending any bearer credentials.
// The exact fingerprint is the identity, as with an SSH host key. Its validity
// dates add nothing, and enforcing them would cut off every device at once.
func pinnedTLS(expected string) *tls.Config {
	return &tls.Config{MinVersion: tls.VersionTLS13, InsecureSkipVerify: true, VerifyConnection: func(cs tls.ConnectionState) error {
		if len(cs.PeerCertificates) != 1 || pin(cs.PeerCertificates[0].Raw) != expected {
			return errors.New("Hub 证书指纹不匹配")
		}
		return nil
	}}
}

func supported(action string) bool {
	switch action {
	case "status", "rotate-admin", "rotate-revoke", "invite-a", "invite-b", "rotate-a", "rotate-b":
		return true
	}
	if _, _, _, ok := parseIssue(action); ok {
		return true
	}
	if raw, ok := strings.CutPrefix(action, "revoke-"); ok {
		return validID(raw, 16)
	}
	for _, prefix := range []string{"remove-", "demote-", "promote-"} {
		if raw, ok := strings.CutPrefix(action, prefix); ok {
			return validID(raw, 64)
		}
	}
	return false
}

func ManageDevice(ctx context.Context, device string, key [32]byte, action string) (Management, error) {
	host, pin, token, err := meshrelay.DeviceCredentials(device)
	if err != nil {
		return Management{}, err
	}
	return requestManagement(ctx, credential{Host: host, Pin: enc.EncodeToString(pin)}, "Device "+enc.EncodeToString(key[:])+"."+enc.EncodeToString(token), action)
}

func Manage(ctx context.Context, adminCode, action string) (Management, error) {
	c, err := parseAdmin(strings.TrimSpace(adminCode))
	if err != nil {
		return Management{}, err
	}
	return requestManagement(ctx, c, "Bearer "+c.Key, action)
}
func requestManagement(ctx context.Context, c credential, auth, action string) (Management, error) {
	var out Management
	if !supported(action) {
		return out, errors.New("不支持此 Hub 管理操作")
	}
	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://"+c.Host+managePath+action, nil)
	if err != nil {
		return out, errors.New("管理码中的 Hub 地址无效")
	}
	req.Header.Set("Authorization", auth)
	// RoundTrip cannot follow redirects. Do not use environment proxies for
	// this one-hop management protocol.
	tr := &http.Transport{TLSClientConfig: pinnedTLS(c.Pin), DisableKeepAlives: true, DisableCompression: true, MaxResponseHeaderBytes: 8192}
	res, err := tr.RoundTrip(req)
	if err != nil {
		return out, err
	}
	defer res.Body.Close()
	switch res.StatusCode {
	case http.StatusOK:
	case http.StatusConflict:
		return out, errStaleMember
	case http.StatusGone:
		return out, errStaleInvite
	case http.StatusTooManyRequests:
		return out, errInviteLimit
	case http.StatusPreconditionFailed:
		return out, errNoAdmin
	case http.StatusUnprocessableEntity:
		return out, errOwnRole
	case http.StatusForbidden:
		return out, errors.New("管理码无效、设备无管理权限或 Hub 版本过低")
	default:
		return out, errors.New("Hub 管理操作失败，请检查服务端身份文件")
	}
	const limit = 32 << 10
	b, err := io.ReadAll(io.LimitReader(res.Body, limit+1))
	if err != nil || len(b) > limit || json.Unmarshal(b, &out) != nil {
		return Management{}, errors.New("Hub 管理响应无效")
	}
	if out.Slots[0].Slot != "A" || out.Slots[1].Slot != "B" || len(out.Members) > maxMembers || len(out.Invitations) > maxInvitations {
		return Management{}, errors.New("Hub 管理状态无效")
	}
	if action == "status" {
		out.Invite = ""
	}
	return out, nil
}

func (h *Hub) manageHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	// This API takes no request body. Also bound net/http's cleanup of
	// rejected requests whose sender keeps the body open.
	_ = http.NewResponseController(w).SetReadDeadline(time.Now().Add(3 * time.Second))
	action := strings.TrimPrefix(r.URL.Path, managePath)
	if r.TLS == nil || r.Method != http.MethodPost || r.ContentLength != 0 ||
		r.URL.RawQuery != "" || r.URL.RawPath != "" || len(r.Header.Values("Origin")) > 0 ||
		!supported(action) || len(r.Header.Values("Authorization")) != 1 {
		http.Error(w, "denied", http.StatusForbidden)
		return
	}
	out, err := h.manage(action, r.Header.Get("Authorization"))
	switch err {
	case errForbidden:
		http.Error(w, "denied", http.StatusForbidden)
		return
	case errStaleInvite:
		http.Error(w, "gone", http.StatusGone)
		return
	case errInviteLimit:
		http.Error(w, "limit", http.StatusTooManyRequests)
		return
	case errNoAdmin:
		http.Error(w, "admin required", http.StatusPreconditionFailed)
		return
	case errOwnRole:
		http.Error(w, "own role", http.StatusUnprocessableEntity)
		return
	}
	if errors.Is(err, errStaleMember) {
		http.Error(w, "stale", http.StatusConflict)
		return
	}
	if err != nil {
		http.Error(w, "save failed", http.StatusInternalServerError)
		return
	}
	_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(5 * time.Second))
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(out)
}

var errStaleMember = errors.New("该设备已不在网络中，请刷新成员列表")

var errOwnRole = errors.New("不能移除本机或撤销最后一个管理员，离开网络请使用「退出网络」")

var errForbidden = errors.New("无管理权限")

// Recheck the live role under the same lock as the mutation, including
// when an administrator rotates credentials or removes another device.
func (h *Hub) authorizeManager(auth string) ([32]byte, bool) {
	if hmac.Equal([]byte(auth), []byte("Bearer "+h.admin)) {
		return [32]byte{}, true
	}
	raw, ok := strings.CutPrefix(auth, "Device ")
	key, token, sep := strings.Cut(raw, ".")
	if ok && sep && validSecret(key) && validSecret(token) {
		k, _ := enc.DecodeString(key)
		t, _ := enc.DecodeString(token)
		hash := sha256.Sum256(t)
		for _, m := range h.members {
			if m.Admin && m.Key == [32]byte(k) && hmac.Equal(m.TokenHash[:], hash[:]) {
				return m.Key, true
			}
		}
	}
	return [32]byte{}, false
}

func (h *Hub) manage(action, auth string) (Management, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	issuer, ok := h.authorizeManager(auth)
	if !ok || !supported(action) {
		return Management{}, errForbidden
	}
	var secret string
	switch {
	case strings.HasPrefix(action, "issue-") || strings.HasPrefix(action, "revoke-"):
		var err error
		secret, err = h.editInvitation(action, issuer)
		if err != nil {
			return Management{}, err
		}
		action = "status"
	case strings.HasPrefix(action, "remove-") || strings.HasPrefix(action, "demote-") || strings.HasPrefix(action, "promote-"):
		demote, promote := strings.HasPrefix(action, "demote-"), strings.HasPrefix(action, "promote-")
		i := slices.IndexFunc(h.members, func(r registration) bool {
			return r.RemoveAction() == action || r.DemoteAction() == action || r.PromoteAction() == action
		})
		if i < 0 || demote && !h.members[i].Admin {
			return Management{}, errStaleMember
		}
		key := h.members[i].Key
		// A device must not lock everyone out by a slip on its own row.
		// The management code from the server can still do anything.
		others := slices.ContainsFunc(h.members, func(r registration) bool { return r.Admin && r.Key != key })
		if key == issuer && !promote && !(demote && others) {
			return Management{}, errOwnRole
		}
		next := slices.Clone(h.members)
		if demote || promote {
			next[i].Admin = promote
		} else {
			next = slices.Delete(next, i, i+1)
		}
		if err := h.saveGroup(next, activeInvitations(h.invitations, next, time.Now().Unix()), h.admin); err != nil {
			return Management{}, err
		}
		if !demote && !promote {
			h.revoke(key)
		}
		action = "status"
	case action == "rotate-admin" || action == "rotate-revoke":
		next := slices.Clone(h.members)
		if action == "rotate-revoke" {
			for i := range next {
				next[i].Admin = false
			}
		}
		if err := h.saveGroup(next, nil, newSecret()); err != nil {
			return Management{}, err
		}
		secret = h.adminCode()
		action = "status"
	}
	out := Management{TimedEnrollment: true, Promotion: true, Invite: secret, GroupAdmin: true, LastSeen: make(map[string]int64), GroupEnabled: true, Members: h.roster(), Host: h.Codes[0].Host, Overlay: h.Codes[0].Overlay.String()}
	for _, m := range h.members {
		out.LastSeen[m.Address.String()] = max(m.LastSeen, h.seen[m.Key])
	}
	for _, v := range activeInvitations(h.invitations, h.members, time.Now().Unix()) {
		out.Invitations = append(out.Invitations, v.Invitation)
	}
	if action != "status" {
		n := 0
		if strings.HasSuffix(action, "-b") {
			n = 1
		}
		if strings.HasPrefix(action, "rotate-") {
			token := newSecret()
			if err := h.persistRotation(n, token); err != nil {
				return Management{}, err
			}
			h.tokens[n] = token
			if old := h.clients[n]; old != nil {
				h.clients[n] = nil
				old.revoked.Store(true)
				old.c.Close()
				if p := h.clients[1-n]; p != nil {
					p.write(websocket.TextMessage, []byte("offline"))
				}
			}
		}
		code := h.Codes[n]
		code.Token = h.tokens[n]
		out.Invite = code.String()
	}
	for j, c := range h.clients {
		info := SlotStatus{Shared: []string{}}
		if c != nil {
			info = c.info
			info.TxBytes = c.tx.Load()
			info.RxBytes = c.rx.Load()
		}
		info.Slot = []string{"A", "B"}[j]
		info.Address = h.Codes[j].Address().String()
		out.Slots[j] = info
	}
	return out, nil
}

func (m Member) DemoteAction() string  { return "demote-" + hex.EncodeToString(m.Key[:]) }
func (m Member) PromoteAction() string { return "promote-" + hex.EncodeToString(m.Key[:]) }
