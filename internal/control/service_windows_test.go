package control

import (
	"errors"
	"testing"

	"golang.org/x/sys/windows"
)

func TestServicePipe(t *testing.T) {
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		t.Fatal(err)
	}
	self, original := user.User.Sid.String(), serviceOwner
	defer func() { serviceOwner = original }()
	dir := t.TempDir()
	if _, err := CallService(dir, []string{"status"}); !errors.Is(err, ErrServiceUnavailable) {
		t.Fatal("missing service", err)
	}
	if _, err := ServeService(dir, "not-a-sid", func([]string) (any, error) { return nil, nil }); err == nil {
		t.Fatal("invalid account accepted")
	}
	serviceOwner = self
	ln, err := ServeService(dir, self, func(args []string) (any, error) { return args, nil })
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	if raw, err := CallService(dir, []string{"status"}); err != nil || string(raw) != `["status"]` {
		t.Fatal(string(raw), err)
	}
	// A pipe created by an ordinary process must not pass for the service.
	serviceOwner = original
	if self != original {
		if _, err := CallService(dir, []string{"mesh", "join", "secret"}); !errors.Is(err, ErrServiceUnavailable) {
			t.Fatal("impostor accepted", err)
		}
	}
}
