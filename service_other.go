//go:build !windows

package main

import (
	"encoding/json"
	"errors"
)

func serviceCall([]string) (json.RawMessage, bool, error) { return nil, false, nil }

func serviceCommand([]string) error {
	return errors.New("服务模式仅支持 Windows")
}
