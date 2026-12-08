//go:build windows

package smtpdpapi

import (
	"encoding/base64"
	"encoding/hex"
	"runtime"
	"strings"
	"syscall"
	"unsafe"
)

type blob struct {
	Size uint32
	Data *byte
}

var crypt = syscall.NewLazyDLL("crypt32.dll").NewProc("CryptUnprotectData")
var free = syscall.NewLazyDLL("kernel32.dll").NewProc("LocalFree")

func unprotect(raw []byte) ([]byte, error) {
	b := raw
	if len(b) < 4 || b[0] != 1 || b[1] != 0 || b[2] != 0 || b[3] != 0 {
		var e error
		b, e = hex.DecodeString(strings.TrimSpace(string(raw)))
		if e != nil {
			b, e = base64.StdEncoding.DecodeString(strings.TrimSpace(string(raw)))
		}
		if e != nil {
			return nil, errRef
		}
		defer clear(b)
	}
	if len(b) < 4 || len(b) > 65536 {
		return nil, errRef
	}
	in := blob{uint32(len(b)), &b[0]}
	var out blob
	ok, _, _ := crypt.Call(uintptr(unsafe.Pointer(&in)), 0, 0, 0, 0, 1, uintptr(unsafe.Pointer(&out)))
	runtime.KeepAlive(b)
	if ok == 0 || out.Data == nil {
		return nil, errRef
	}
	defer free.Call(uintptr(unsafe.Pointer(out.Data)))
	if out.Size == 0 || out.Size > 65536 {
		return nil, errRef
	}
	native := unsafe.Slice(out.Data, int(out.Size))
	defer clear(native)
	return append([]byte(nil), native...), nil
}
