//go:build windows

package main

import (
	"bytes"
	"errors"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Search inputs can include private query parameters. Protect them for this
// Windows user only. No machine-wide mode, UI prompt or plaintext fallback.
func protectQueue(data []byte, open bool) ([]byte, error) {
	return protectUserData(data, open, maxPendingBytes)
}

func protectUserData(data []byte, open bool, limit int) ([]byte, error) {
	if len(data) == 0 || len(data) > limit {
		return nil, errPendingRead
	}
	in := windows.DataBlob{Size: uint32(len(data)), Data: &data[0]}
	var out windows.DataBlob
	var err error
	if open {
		err = windows.CryptUnprotectData(&in, nil, nil, 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &out)
	} else {
		err = windows.CryptProtectData(&in, nil, nil, 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &out)
	}
	if err != nil || out.Data == nil {
		return nil, errors.New("无法使用当前 Windows 用户保护本地任务。")
	}
	defer windows.LocalFree(windows.Handle(unsafe.Pointer(out.Data)))
	if out.Size == 0 || out.Size > uint32(limit) {
		return nil, errPendingRead
	}
	buf := unsafe.Slice(out.Data, int(out.Size))
	defer clear(buf)
	return bytes.Clone(buf), nil
}
