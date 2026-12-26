package relay

import (
	"context"
	"crypto/hmac"
	"crypto/tls"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/gorilla/websocket"
)

const managePath = "/v1/manage/"
const adminPrefix = "xna1."

type Management struct {
	Host         string
	Overlay      string
	Slots        [2]SlotStatus
	GroupEnabled bool     `json:",omitempty"`
	Members      []Member `json:",omitempty"`
	Invite       string   `json:",omitempty"`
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
func pinnedTLS(expected string) *tls.Config {
	return &tls.Config{MinVersion: tls.VersionTLS13, InsecureSkipVerify: true, VerifyConnection: func(cs tls.ConnectionState) error {
		if len(cs.PeerCertificates) != 1 || pin(cs.PeerCertificates[0].Raw) != expected {
			return errors.New("Hub 证书指纹不匹配")
		}
		cert := cs.PeerCertificates[0]
		if time.Now().Before(cert.NotBefore) || time.Now().After(cert.NotAfter) {
			return errors.New("Hub 证书不在有效期内")
		}
		return nil
	}}
}

func supported(action string) bool {
	switch action {
	case "status", "group", "invite-a", "invite-b", "rotate-a", "rotate-b":
		return true
	}
	return false
}

func Manage(ctx context.Context, adminCode, action string) (Management, error) {
	var out Management
	if !supported(action) {
		return out, errors.New("不支持此 Hub 管理操作")
	}
	c, err := parseAdmin(strings.TrimSpace(adminCode))
	if err != nil {
		return out, err
	}
	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://"+c.Host+managePath+action, nil)
	if err != nil {
		return out, errors.New("管理码中的 Hub 地址无效")
	}
	req.Header.Set("Authorization", "Bearer "+c.Key)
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
	case http.StatusForbidden:
		return out, errors.New("Hub 管理码无效或当前 Hub 不支持管理")
	default:
		return out, errors.New("Hub 管理操作失败，请检查服务端身份文件")
	}
	const limit = 16 << 10
	b, err := io.ReadAll(io.LimitReader(res.Body, limit+1))
	if err != nil || len(b) > limit || json.Unmarshal(b, &out) != nil {
		return Management{}, errors.New("Hub 管理响应无效")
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
		!supported(action) || len(r.Header.Values("Authorization")) != 1 || !hmac.Equal([]byte(r.Header.Get("Authorization")), []byte("Bearer "+h.admin)) {
		http.Error(w, "denied", http.StatusForbidden)
		return
	}
	out, err := h.manage(action)
	if err != nil {
		http.Error(w, "save failed", http.StatusInternalServerError)
		return
	}
	_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(5 * time.Second))
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(out)
}

func (h *Hub) manage(action string) (Management, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := Management{GroupEnabled: true, Members: h.roster(), Host: h.Codes[0].Host, Overlay: h.Codes[0].Overlay.String()}
	if action == "group" {
		out.Invite = h.GroupCode()
	} else if action != "status" {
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
