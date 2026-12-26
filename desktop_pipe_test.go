package main

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"testing"
)

func runTestPipe(t *testing.T) {
	var m hubManager
	d := newDesk()
	d.open = nil
	p := &profile{d: d, saved: savedProfile{Tray: true}}
	auto := false
	decoder, encoder := json.NewDecoder(os.Stdin), json.NewEncoder(os.Stdout)
	for {
		var msg struct {
			Method string
			Args   []json.RawMessage
		}
		if err := decoder.Decode(&msg); err != nil {
			if err == io.EOF {
				return
			}
			t.Fatal("invalid IPC request")
		}
		var result any
		var err error
		var value string
		if len(msg.Args) > 0 {
			_ = json.Unmarshal(msg.Args[0], &value)
		}
		switch msg.Method {
		case "Panel.HubLogin":
			result, err = m.login(context.Background(), value)
		case "Panel.HubAction":
			result, err = m.manage(context.Background(), value)
		case "Panel.HubLogout":
			m.logout()
		case "Panel.ServiceStatus":
			result = ServiceStatus{State: "未安装"}
		case "Panel.Preferences":
			prefs := p.preferences()
			prefs.AutoStart = auto
			result = prefs
		case "Panel.SetPreferences":
			var remember, tray, rememberRoutes bool
			if len(msg.Args) != 4 {
				t.Fatal("invalid preference arguments")
			}
			for i, target := range []*bool{&remember, &auto, &tray, &rememberRoutes} {
				if json.Unmarshal(msg.Args[i], target) != nil {
					t.Fatal("bad preference")
				}
			}
			err = p.set(remember, tray, rememberRoutes)
		default:
			t.Fatal("unexpected control")
		}
		reply := map[string]any{"result": result}
		if err != nil {
			reply = map[string]any{"error": err.Error()}
		}
		if encoder.Encode(reply) != nil {
			t.Fatal("IPC reply failed")
		}
	}
}
