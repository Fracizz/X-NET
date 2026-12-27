//go:build !windows

package main

import "errors"

func prepareCLI([]string)                     {}
func primaryDesktop() bool                    { return true }
func newProfile(d *Desk, dir string) *profile { return &profile{d: d} }
func desktop(*profile) error                  { return errors.New("当前系统请使用 daemon 或 hub 子命令") }
