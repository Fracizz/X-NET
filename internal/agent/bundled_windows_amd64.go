package agent

import (
	_ "embed"

	"golang.org/x/sys/windows"
)

//go:embed agent-cli-x-windows-amd64.exe
var binary []byte

//go:embed LICENSE-agent-cli-x.txt
var license []byte

func program() (string, error) {
	base := windows.FOLDERID_LocalAppData
	if windows.GetCurrentProcessToken().IsElevated() {
		// Never run an elevated helper from a per-user writable directory.
		base = windows.FOLDERID_ProgramFiles
	}
	dir, err := windows.KnownFolderPath(base, 0)
	if err != nil {
		return "", err
	}
	return materialize(dir, binary, license)
}
