package main

import (
	"os"

	"golang.org/x/sys/windows"
)

// The GUI build still accepts commands. Only borrow an existing console,
// never create one, and keep any pipes or files supplied by the caller.
func prepareCLI(args []string) {
	if len(args) == 2 && args[0] == "service" && (args[1] == runRetired || args[1] == runMesh) {
		return
	}
	in, out, stderr := validStream(os.Stdin), validStream(os.Stdout), validStream(os.Stderr)
	if in && out && stderr {
		return
	}
	const attachParentProcess = 0xffffffff
	attach := windows.NewLazySystemDLL("kernel32.dll").NewProc("AttachConsole")
	if ok, _, _ := attach.Call(attachParentProcess); ok == 0 {
		return
	}
	// Go initialized os.Stdin/Stdout/Stderr before the console was attached.
	if !in {
		os.Stdin = consoleStream("CONIN$", os.Stdin)
	}
	if !out {
		os.Stdout = consoleStream("CONOUT$", os.Stdout)
	}
	if !stderr {
		os.Stderr = consoleStream("CONOUT$", os.Stderr)
	}
}

func validStream(f *os.File) bool {
	_, err := windows.GetFileType(windows.Handle(f.Fd()))
	return err == nil
}

func consoleStream(name string, fallback *os.File) *os.File {
	f, err := os.OpenFile(name, os.O_RDWR, 0)
	if err != nil {
		return fallback
	}
	return f
}
