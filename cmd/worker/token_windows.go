package main

import (
	"bytes"
	"unsafe"

	"golang.org/x/sys/windows"
)

// DPAPI defaults to the current user. Bind the ciphertext to its destination
// too, so editing worker.json cannot redirect a saved token to another host.
func (s settings) tokenData(data []byte, protect bool) ([]byte, error) {
	if len(data) == 0 {
		return nil, nil
	}
	binding := []byte("VoxQuill\x00" + s.Server + "\x00" + s.Node)
	entropy := windows.DataBlob{Size: uint32(len(binding)), Data: &binding[0]}
	in := windows.DataBlob{Size: uint32(len(data)), Data: &data[0]}
	var out windows.DataBlob
	var err error
	if protect {
		err = windows.CryptProtectData(&in, nil, &entropy, 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &out)
	} else {
		err = windows.CryptUnprotectData(&in, nil, &entropy, 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &out)
	}
	if err != nil {
		return nil, err
	}
	defer windows.LocalFree(windows.Handle(unsafe.Pointer(out.Data)))
	buf := unsafe.Slice(out.Data, out.Size)
	defer clear(buf)
	return bytes.Clone(buf), nil
}
