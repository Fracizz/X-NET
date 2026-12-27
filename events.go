package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
)

// events records what happened to this device's network, so that a dropped
// connection can be explained afterwards. Never log command arguments: they
// can contain invitations, management codes and relay credentials.
var events = slog.New(slog.DiscardHandler)

const (
	eventFile  = "x-net.log"
	eventLimit = 1 << 20
	eventTail  = 256 << 10
)

// eventLog keeps the current file and one predecessor. A full disk or a
// missing directory must never interrupt the network.
type eventLog struct {
	mu   sync.Mutex
	path string
	f    *os.File
	size int64
}

// openEvents starts logging to dir. The caller owns the network, so only one
// process writes to the file.
func openEvents(dir string) io.Closer {
	l := &eventLog{path: filepath.Join(dir, eventFile)}
	events = slog.New(slog.NewTextHandler(l, nil))
	return l
}

func (l *eventLog) Write(b []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.f != nil && l.size+int64(len(b)) > eventLimit {
		_ = l.f.Close()
		l.f = nil
		_ = os.Rename(l.path, l.path+".1")
	}
	if l.f == nil {
		if err := os.MkdirAll(filepath.Dir(l.path), 0700); err != nil {
			return 0, err
		}
		f, err := os.OpenFile(l.path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
		if err != nil {
			return 0, err
		}
		l.f, l.size = f, 0
		if info, err := f.Stat(); err == nil {
			l.size = info.Size()
		}
	}
	n, err := l.f.Write(b)
	l.size += int64(n)
	return n, err
}

func (l *eventLog) Close() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.f == nil {
		return nil
	}
	err := l.f.Close()
	l.f = nil
	return err
}

// readEvents returns the newest whole lines of both files.
func readEvents(dir string) string {
	var b []byte
	for _, suffix := range []string{".1", ""} {
		part, err := os.ReadFile(filepath.Join(dir, eventFile+suffix))
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			part = []byte("无法读取日志：" + err.Error() + "\n")
		}
		b = append(b, part...)
	}
	if len(b) > eventTail {
		b = b[len(b)-eventTail:]
		if i := strings.IndexByte(string(b), '\n'); i >= 0 {
			b = b[i+1:]
		}
	}
	return string(b)
}

// diagnosis is a report the user can send to someone else. The state holds
// names, addresses and public fingerprints, but no keys or codes.
func diagnosis(s State, dir string) string {
	state, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		state = []byte(err.Error())
	}
	return fmt.Sprintf("X-Net %s\n系统 %s/%s\n时间 %s\n\n== 当前状态 ==\n%s\n\n== 运行日志 ==\n%s",
		appVersion, runtime.GOOS, runtime.GOARCH, time.Now().Format(time.RFC3339), state, readEvents(dir))
}

// writeDiagnosis never replaces an existing file.
func writeDiagnosis(path, text string) error {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return fmt.Errorf("无法保存诊断信息：%w", err)
	}
	_, err = f.WriteString(text)
	return errors.Join(err, f.Close())
}

func diagnosisName() string { return "x-net-diagnose-" + time.Now().Format("20060102-150405") + ".txt" }

// diagnoseCommand also works while X-Net is not running, which may be the
// very problem to look into.
func diagnoseCommand(dir string, args []string) error {
	if len(args) > 1 {
		return errors.New("用法：x-net diagnose [文件]")
	}
	path := diagnosisName()
	if len(args) == 1 {
		path = args[0]
	}
	var text string
	raw, err := localCall(dir, []string{"diagnose"})
	if err == nil {
		err = json.Unmarshal(raw, &text)
	}
	if err != nil {
		text = diagnosis(State{Name: computerName(), Problem: "X-Net 未运行或无法连接：" + err.Error()}, dir)
	}
	if err = writeDiagnosis(path, text); err != nil {
		return err
	}
	if full, err := filepath.Abs(path); err == nil {
		path = full
	}
	fmt.Println(path)
	return nil
}
