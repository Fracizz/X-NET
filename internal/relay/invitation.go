package relay

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
)

const maxInvitations = 32

// Only the metadata is returned by status. The secret is shown once at creation.
type Invitation struct {
	ID        string
	Expires   int64
	Remaining int
}
type invitationRecord struct {
	Invitation
	Hash   [32]byte
	Issuer [32]byte
}

var errInviteLimit = errors.New("有效邀请已达上限，请先撤销旧邀请")
var errNoAdmin = errors.New("请先在设备上导入管理码成为管理员")

func validID(s string, size int) bool {
	if len(s) != size || strings.ToLower(s) != s {
		return false
	}
	_, err := hex.DecodeString(s)
	return err == nil
}

func InviteAction(minutes, uses int) (string, error) {
	if !slices.Contains([]int{5, 30, 60, 1440}, minutes) || uses < 1 || uses > maxMembers-1 {
		return "", errors.New("有效期可选 5、30、60、1440 分钟，使用次数为 1 至 16")
	}
	return fmt.Sprintf("issue-%d-%d", minutes, uses), nil
}

func parseIssue(action string) (int, int, string, bool) {
	parts := strings.Split(action, "-")
	if (len(parts) != 3 && len(parts) != 4) || parts[0] != "issue" {
		return 0, 0, "", false
	}
	mins, _ := strconv.Atoi(parts[1])
	uses, _ := strconv.Atoi(parts[2])
	name, err := InviteAction(mins, uses)
	var replace string
	if len(parts) == 4 {
		replace = parts[3]
		if !validID(replace, 16) {
			return 0, 0, "", false
		}
		name += "-" + replace
	}
	return mins, uses, replace, err == nil && name == action
}

func activeInvitations(records []invitationRecord, members []registration, now int64) []invitationRecord {
	return slices.DeleteFunc(slices.Clone(records), func(v invitationRecord) bool {
		return v.Expires <= now || v.Remaining <= 0 || !slices.ContainsFunc(members, func(m registration) bool {
			return m.Admin && (v.Issuer == [32]byte{} || v.Issuer == m.Key)
		})
	})
}

// consumeInvitation takes one use and returns the ID of the matching invitation.
func consumeInvitation(records []invitationRecord, secret string) string {
	if !validSecret(secret) {
		return ""
	}
	sum := sha256.Sum256([]byte(secret))
	for i, v := range records {
		if hmac.Equal(v.Hash[:], sum[:]) {
			records[i].Remaining--
			return v.ID
		}
	}
	return ""
}

// Call under h.mu. Never publish a credential or decrement a use until the
// identity file (including membership) has been atomically replaced.
func (h *Hub) saveGroup(members []registration, invites []invitationRecord, admin string) error {
	if err := h.persist(func(c *config) { c.Members, c.Invitations, c.Admin = members, invites, admin }); err != nil {
		return err
	}
	h.members, h.invitations, h.admin = members, invites, admin
	return nil
}

func (h *Hub) editInvitation(action string, issuer [32]byte) (string, error) {
	now := time.Now().Unix()
	next := activeInvitations(h.invitations, h.members, now)
	mins, uses, id, issue := parseIssue(action)
	if !issue {
		id = strings.TrimPrefix(action, "revoke-")
	}
	if id != "" {
		index := slices.IndexFunc(next, func(v invitationRecord) bool { return v.ID == id })
		if index < 0 {
			return "", errStaleInvite
		}
		next = slices.Delete(next, index, index+1)
	}
	code := ""
	if issue {
		if !slices.ContainsFunc(h.members, func(m registration) bool { return m.Admin }) {
			return "", errNoAdmin
		}
		if len(next) >= maxInvitations {
			return "", errInviteLimit
		}
		var buf [8]byte
		rand.Read(buf[:])
		secret := newSecret()
		expires := now + int64(mins*60)
		next = append(next, invitationRecord{Invitation: Invitation{ID: hex.EncodeToString(buf[:]), Expires: expires, Remaining: uses}, Hash: sha256.Sum256([]byte(secret)), Issuer: issuer})
		b, _ := json.Marshal(credential{h.Codes[0].Host, h.Codes[0].Pin, secret})
		code = GroupPrefix + enc.EncodeToString(b)
	}
	if err := h.saveGroup(h.members, next, h.admin); err != nil {
		return "", err
	}
	return code, nil
}

var errStaleInvite = errors.New("邀请已失效，请刷新列表")
