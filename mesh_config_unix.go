//go:build !windows

package main

import (
	"os"
	"syscall"

	"golang.org/x/sys/unix"
)

const meshFilename = "mesh.json"

func meshPrivate(info os.FileInfo) bool {
	stat, ok := info.Sys().(*syscall.Stat_t)
	return ok && stat.Uid == uint32(os.Geteuid()) && info.Mode().Perm()&0077 == 0
}
func machineScope(string) bool                             { return false }
func meshLock(f *os.File) error                            { return unix.Flock(int(f.Fd()), unix.LOCK_EX) }
func protectMeshData(_ string, raw []byte) ([]byte, error) { return raw, nil }
func openMeshData(_ string, raw []byte) ([]byte, error)    { return raw, nil }
