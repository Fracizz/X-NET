//go:build !windows

package main

import "errors"

func serviceCommand([]string) error {
	return errors.New("服务模式仅支持 Windows")
}
