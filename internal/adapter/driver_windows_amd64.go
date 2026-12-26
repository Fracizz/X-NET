package adapter

import (
	"bytes"
	_ "embed"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"

	"golang.org/x/sys/windows"
)

//go:embed wintun.dll
var driver []byte

//go:embed LICENSE-Wintun.txt
var license []byte

// The Go Wintun binding loads wintun.dll by basename. Preload our verified
// binary by absolute path, retaining its reference until process exit.
var loadWintun = sync.OnceValue(func() error {
	var handle windows.Handle
	name, err := windows.UTF16PtrFromString("wintun.dll")
	if err != nil {
		return err
	}
	if windows.GetModuleHandleEx(windows.GET_MODULE_HANDLE_EX_FLAG_UNCHANGED_REFCOUNT, name, &handle) == nil {
		return errors.New("已加载其他 Wintun 组件，请重新启动 X-Net")
	}
	base, err := windows.KnownFolderPath(windows.FOLDERID_ProgramFiles, 0)
	if err != nil {
		return err
	}
	dir := filepath.Join(base, "X-Net-Wintun-0.14.1-x64")
	if err = os.Mkdir(dir, 0755); err != nil && !errors.Is(err, os.ErrExist) {
		return err
	}
	if err = checkFile(dir); err != nil {
		return err
	}
	if err = install(filepath.Join(dir, "LICENSE-Wintun.txt"), license); err != nil {
		return err
	}
	path := filepath.Join(dir, "wintun.dll")
	if err = install(path, driver); err != nil {
		return err
	}
	_, err = windows.LoadLibraryEx(path, 0, windows.LOAD_LIBRARY_SEARCH_SYSTEM32)
	return err
})

func checkFile(path string) error {
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return err
	}
	flags, err := windows.GetFileAttributes(p)
	if err != nil {
		return err
	}
	if flags&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 {
		return fmt.Errorf("组件路径不能是重解析点：%s", path)
	}
	return nil
}

func install(path string, data []byte) error {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0644)
	if err == nil {
		_, err = f.Write(data)
		err = errors.Join(err, f.Close())
		if err != nil {
			_ = os.Remove(path)
			return err
		}
	} else if !errors.Is(err, os.ErrExist) {
		return err
	}
	if err = checkFile(path); err != nil {
		return err
	}
	got, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	if !bytes.Equal(got, data) {
		return fmt.Errorf("组件文件与内嵌版本不一致：%s", path)
	}
	return nil
}
