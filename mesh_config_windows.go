package main

import (
	"os"

	"golang.org/x/sys/windows"
)

const meshFilename = "mesh.dpapi"

func meshPrivate(os.FileInfo) bool { return true }
func meshLock(f *os.File) error {
	return windows.LockFileEx(windows.Handle(f.Fd()), windows.LOCKFILE_EXCLUSIVE_LOCK, 0, 1, 0, &windows.Overlapped{})
}
func protectMeshData(raw []byte) ([]byte, error) { return protectProfile(raw) }
func openMeshData(raw []byte) ([]byte, error)    { return unprotectProfile(raw) }
