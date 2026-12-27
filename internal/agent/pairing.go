package agent

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/netip"
	"os/exec"
	"regexp"
	"strings"
	"time"
)

// A code carries no commands or alias. The caller must match the address
// against its current X-Net session before registering the peer.
type Pairing struct {
	endpoint           netip.AddrPort
	fingerprint, token string
}

func (p Pairing) Address() string { return p.endpoint.Addr().String() }

func (p Pairing) CheckDigits() string {
	fp := strings.ToUpper(p.fingerprint)
	return fp[:4] + " " + fp[4:8] + " " + fp[8:12]
}

func (p Pairing) Code() string {
	return strings.Join([]string{"xai1", p.endpoint.String(), p.fingerprint, p.token}, ":")
}

func ParseCode(code string) (Pairing, error) {
	invalid := errors.New("请从另一台电脑的「AI 调度」复制完整的 AI 配对码（xai1:），组网邀请码不能用于配对")
	if len(code) > 200 {
		return Pairing{}, invalid
	}
	parts := strings.Split(strings.TrimSpace(code), ":")
	if len(parts) != 5 || parts[0] != "xai1" {
		return Pairing{}, invalid
	}
	addr, err := netip.ParseAddrPort(parts[1] + ":" + parts[2])
	if err != nil || !addr.Addr().Is4() || !addr.Addr().IsPrivate() || addr.Port() == 0 || !validHex(parts[3], 64) || !validHex(parts[4], 48) {
		return Pairing{}, invalid
	}
	return Pairing{addr, parts[3], parts[4]}, nil
}

func validHex(s string, n int) bool {
	_, err := hex.DecodeString(s)
	return err == nil && len(s) == n
}

func exitCode(err error) int {
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		return exit.ExitCode()
	}
	return -1
}

var aliasPattern = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,63}$`)

func ValidAlias(name string) bool { return aliasPattern.MatchString(name) }

// Pair checks all aliases, including those beyond the desktop display limit.
// The CLI verifies the full pinned fingerprint and token before persisting.
func (p Pairing) Pair(name string, stillOnline func() bool) ([]Peer, error) {
	if !ValidAlias(name) {
		return nil, errors.New("请用字母或数字开头，可含点、短横线和下划线，最多 64 个字符")
	}
	data, err := desktop("", "peer", "list")
	if err != nil {
		return nil, err
	}
	list, err := allPeers(data)
	if err != nil {
		return nil, err
	}
	for _, existing := range list {
		if strings.EqualFold(existing.Name, name) {
			return nil, errors.New("这个名称已配对，请使用已有设备或换个名称")
		}
	}
	if !stillOnline() {
		return nil, errors.New("设备已离线或发生变化，请取消后重新选择")
	}
	raw, err := desktop(p.token, "peer", "add", name, p.endpoint.String(), "--fingerprint", "sha256:"+p.fingerprint, "--token", "-")
	if err != nil {
		return nil, connectionError(err)
	}
	var result struct {
		Added string
		Info  struct{ OS string }
	}
	if json.Unmarshal(raw, &result) != nil || result.Added != name {
		return nil, errors.New("无法确认配对结果，请刷新已配对设备")
	}
	return append([]Peer{{Name: name, OS: result.Info.OS}}, list[:min(len(list), maxPeers-1)]...), nil
}

func Verify(name string) error {
	if !ValidAlias(name) {
		return errors.New("设备别名无效")
	}
	_, err := desktop("", "info", name)
	if err != nil {
		return connectionError(err)
	}
	return nil
}

func connectionError(err error) error {
	switch exitCode(err) {
	case 100:
		return errors.New("无法连接，请确认对方已上线并启动 Agent CLI X 服务")
	case 101, 102:
		return errors.New("对方未授权或授权已撤销，请向对方索取新的配对码")
	case 106:
		return errors.New("设备指纹不匹配，已停止连接。请向对方核实设备身份")
	case 109:
		return errors.New("未找到设备或本机配置异常，请刷新配对列表")
	default:
		if exitCode(err) >= 0 {
			return errors.New("连接失败，请检查对方服务和授权状态")
		}
		return err
	}
}

type Grant struct {
	Name    string
	Created time.Time
}

var grantName = regexp.MustCompile(`^xnet-ai-[0-9a-f]{12}$`)

func Grants() ([]Grant, error) {
	raw, err := desktop("", "token", "list")
	if err != nil {
		if exitCode(err) == 109 {
			return nil, errors.New("尚未初始化或配置异常，请先检查本机 Agent CLI X")
		}
		return nil, err
	}
	var list []Grant
	if json.Unmarshal(raw, &list) != nil {
		return nil, errors.New("无法读取本机授权")
	}
	var grants []Grant
	for _, g := range list {
		if grantName.MatchString(g.Name) {
			grants = append(grants, g)
		}
	}
	return grants, nil
}

func Revoke(name string) error {
	if !grantName.MatchString(name) {
		return errors.New("只能撤销 X-Net 生成的授权")
	}
	_, err := desktop("", "token", "remove", name)
	return err
}

// Issue is called only after confirming local remote access. Never force
// initialization, replace an existing listener or export the default token.
func Issue(address string) (Pairing, string, error) {
	ip, err := netip.ParseAddr(address)
	if err != nil || !ip.Is4() || !ip.IsPrivate() {
		return Pairing{}, "", errors.New("本机虚拟地址无效")
	}
	raw, err := desktop("", "whoami")
	if exitCode(err) == 109 {
		raw, err = desktop("", "init", "--listen", netip.AddrPortFrom(ip, 47821).String())
	}
	if err != nil {
		return Pairing{}, "", errors.New("无法读取或初始化 Agent CLI X，请检查本机配置和安装")
	}
	var self struct{ Listen, Fingerprint string }
	if json.Unmarshal(raw, &self) != nil || !strings.HasPrefix(self.Fingerprint, "sha256:") || !validHex(self.Fingerprint[7:], 64) {
		return Pairing{}, "", errors.New("无法确认本机 Agent CLI X 指纹")
	}
	listen, err := netip.ParseAddrPort(self.Listen)
	if err != nil || listen.Port() == 0 || (!listen.Addr().IsUnspecified() && listen.Addr() != ip) {
		return Pairing{}, "", errors.New("现有 Agent CLI X 监听地址不包含本机虚拟 IP，请先检查其配置")
	}
	var id [6]byte
	rand.Read(id[:])
	name := "xnet-ai-" + hex.EncodeToString(id[:])
	raw, err = desktop("", "token", "add", name, "--no-relay")
	if err != nil {
		return Pairing{}, "", errors.New("生成授权失败，请检查本机 Agent CLI X 和授权列表")
	}
	var grant struct{ Token, Serve string }
	if json.Unmarshal(raw, &grant) != nil || !validHex(grant.Token, 48) {
		err = errors.New("未能读取配对码")
	} else if grant.Serve == "not_running" {
		err = Start()
	}
	if err != nil {
		if Revoke(name) != nil {
			err = errors.Join(err, errors.New("请在「管理授权」中撤销 "+name))
		}
		return Pairing{}, "", err
	}
	return Pairing{netip.AddrPortFrom(ip, listen.Port()), strings.TrimPrefix(self.Fingerprint, "sha256:"), grant.Token}, name, nil
}

// Start resumes an existing configuration without issuing another grant.
func Start() error {
	if _, err := desktop("", "serve"); err != nil {
		return errors.New("未能启动 Agent CLI X，请检查服务是否已运行、端口被占用或本机地址已变化")
	}
	return nil
}
