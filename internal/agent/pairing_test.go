package agent

import (
	"strings"
	"testing"
)

func TestPairCode(t *testing.T) {
	code := "xai1:10.89.0.2:53900:" + strings.Repeat("a1", 32) + ":" + strings.Repeat("0f", 24)
	p, err := ParseCode(" \n" + code + "\r\n")
	if err != nil || p.Code() != code || p.Address() != "10.89.0.2" || p.endpoint.String() != "10.89.0.2:53900" {
		t.Fatal("code round trip failed")
	}
	for _, bad := range []string{
		"xni1.fake", strings.Replace(code, "xai1", "xai2", 1), code + "\nextra", code[:len(code)-1], code + "a", code[:len(code)-1] + "g",
		strings.Replace(code, "53900", "0", 1), strings.Replace(code, "53900", "65536", 1),
		strings.Replace(code, "10.89.0.2", "127.0.0.1", 1), strings.Replace(code, "10.89.0.2", "example.com", 1),
		strings.Replace(code, "a1", "xx", 1), strings.Repeat("x", 500),
	} {
		if _, err := ParseCode(bad); err == nil || strings.Contains(err.Error(), strings.Repeat("0f", 10)) {
			t.Fatal("bad code accepted or leaked")
		}
	}
	for _, bad := range []string{"default", "office", "xnet-ai-12", "xnet-ai-badbadbadbad-1"} {
		if Revoke(bad) == nil {
			t.Fatal("accepted unrelated token")
		}
	}
	for _, bad := range []string{"", "--help", "@all", "pc;exec", "bad name", strings.Repeat("a", 65)} {
		if ValidAlias(bad) {
			t.Fatal("accepted unsafe alias")
		}
	}
}
