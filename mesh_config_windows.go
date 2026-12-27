package main

import (
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/windows"
)

const meshFilename = "mesh.dpapi"

func meshPrivate(os.FileInfo) bool { return true }
func meshLock(f *os.File) error {
	return windows.LockFileEx(windows.Handle(f.Fd()), windows.LOCKFILE_EXCLUSIVE_LOCK, 0, 1, 0, &windows.Overlapped{})
}

// The boot service has no user profile. Its private directory holds the same
// file under a machine-scope key, readable by administrators and SYSTEM only.
func machineScope(dir string) bool {
	root, err := serviceDir()
	return err == nil && strings.EqualFold(filepath.Dir(dir), root)
}
func protectMeshData(dir string, raw []byte) ([]byte, error) {
	return protectBlob(raw, true, machineScope(dir))
}
func openMeshData(dir string, raw []byte) ([]byte, error) {
	return protectBlob(raw, false, machineScope(dir))
}
