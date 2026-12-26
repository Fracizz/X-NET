package main

import (
	"bytes"
	"errors"
	"unsafe"

	"golang.org/x/sys/windows"
)

func newProfile(d *Desk, dir string) *profile {
	p := readProfile(d, dir, protectProfile, unprotectProfile)
	p.guard = desktopAllowed
	return p
}

func protectProfile(data []byte) ([]byte, error)   { return dpapi(data, true) }
func unprotectProfile(data []byte) ([]byte, error) { return dpapi(data, false) }

// User-scoped DPAPI. Neither the machine-wide flag nor plaintext fallback is
// used. The context distinguishes this cache from unrelated DPAPI blobs.
func dpapi(data []byte, encrypt bool) ([]byte, error) {
	return protectBlob(data, encrypt, false)
}

// Service grants use an independent machine-scope blob readable at boot.
// Its enclosing directory is accessible only to administrators and SYSTEM.
func protectBlob(data []byte, encrypt, machine bool) ([]byte, error) {
	if len(data) == 0 {
		return nil, errors.New("本机设置为空")
	}
	label := []byte("X-Net desktop profile v1")
	flags := uint32(windows.CRYPTPROTECT_UI_FORBIDDEN)
	if machine {
		label = []byte("X-Net service profile v1")
		if encrypt {
			flags |= windows.CRYPTPROTECT_LOCAL_MACHINE
		}
	}
	entropy := windows.DataBlob{Size: uint32(len(label)), Data: &label[0]}
	in := windows.DataBlob{Size: uint32(len(data)), Data: &data[0]}
	var out windows.DataBlob
	var err error
	if encrypt {
		err = windows.CryptProtectData(&in, nil, &entropy, 0, nil, flags, &out)
	} else {
		err = windows.CryptUnprotectData(&in, nil, &entropy, 0, nil, flags, &out)
	}
	if err != nil {
		return nil, err
	}
	defer windows.LocalFree(windows.Handle(unsafe.Pointer(out.Data)))
	buf := unsafe.Slice(out.Data, out.Size)
	defer clear(buf)
	return bytes.Clone(buf), nil
}
