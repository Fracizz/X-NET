package control

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestLocal(t *testing.T) {
	for _, label := range []string{"公司", "家"} {
		dir := t.TempDir()
		ln, err := Serve(dir, func(args []string) (any, error) {
			if len(args) == 0 {
				return nil, errors.New("指定子命令")
			}
			return append([]string{label}, args...), nil
		})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { ln.Close() })
		if other, err := Serve(dir, func([]string) (any, error) { return nil, nil }); err == nil {
			other.Close()
			t.Fatal("allowed second instance")
		}
		if _, err := Call(dir, nil); err == nil || err.Error() != "指定子命令" {
			t.Error(err)
		}
		var wg sync.WaitGroup
		for range 4 {
			wg.Go(func() {
				got, err := Call(dir, []string{"add", "192.168.1.0/24", "a\nb"})
				want, _ := json.Marshal([]string{label, "add", "192.168.1.0/24", "a\nb"})
				if err != nil || !bytes.Equal(got, want) {
					t.Errorf("response %q: %v", got, err)
				}
			})
		}
		wg.Wait()
	}
}

func TestLimits(t *testing.T) {
	dir := t.TempDir()
	ln, err := Serve(dir, func(args []string) (any, error) {
		if len(args) != 1 || args[0] != "big" {
			t.Error("malformed request reached handler")
		}
		return strings.Repeat("x", responseLimit), nil
	})
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	if _, err := Call(dir, []string{strings.Repeat("x", requestLimit)}); !errors.Is(err, errSize) {
		t.Error(err)
	}
	if _, err := Call(dir, []string{"big"}); err == nil || err.Error() != errSize.Error() {
		t.Error(err)
	}

	for _, bad := range [][]byte{binary.BigEndian.AppendUint32(nil, requestLimit+1), binary.BigEndian.AppendUint32(nil, 0), append(binary.BigEndian.AppendUint32(nil, 4), "null"...)} {
		ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
		c, err := dial(ctx, dir)
		cancel()
		if err != nil {
			t.Fatal(err)
		}
		if err = c.SetDeadline(time.Now().Add(2 * time.Second)); err != nil {
			t.Fatal(err)
		}
		if _, err = c.Write(bad); err != nil {
			t.Fatal(err)
		}
		if _, err = c.Read(make([]byte, 1)); err == nil {
			t.Error("malformed request accepted")
		}
		c.Close()
	}
}
