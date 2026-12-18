//go:build windows

package main

import (
	"runtime"
	"testing"

	"golang.org/x/sys/windows"
)

func TestPickerRejectsMissingOwner(t *testing.T) {
	folder := t.TempDir()
	for _, hwnd := range []uintptr{0, ^uintptr(0)} {
		if path, err := pickFolder("", hwnd); path != "" || err != windows.ERROR_INVALID_WINDOW_HANDLE {
			t.Fatalf("invalid HWND %x: path=%q, error=%v", hwnd, path, err)
		}
		if err := openFolder(folder, hwnd); err != windows.ERROR_INVALID_WINDOW_HANDLE {
			t.Fatalf("open folder with invalid HWND %x: error=%v", hwnd, err)
		}
	}
}

func TestPickerOrigin(t *testing.T) {
	work := windows.Rect{Left: -1920, Right: 0, Top: 40, Bottom: 1080}
	for _, tc := range []struct {
		name         string
		host, dialog windows.Rect
		x, y         int32
	}{
		{"secondary monitor", windows.Rect{Left: -1750, Right: -550, Top: 100, Bottom: 900},
			windows.Rect{Left: 200, Right: 1000, Top: 50, Bottom: 650}, -1550, 200},
		{"left and top taskbar", windows.Rect{Left: -1950, Right: -1450, Bottom: 400},
			windows.Rect{Right: 900, Bottom: 700}, -1920, 40},
		{"bottom right", windows.Rect{Left: -500, Right: 40, Top: 720, Bottom: 1080},
			windows.Rect{Right: 900, Bottom: 700}, -900, 380},
		{"dialog larger than work area", windows.Rect{Left: -1800, Right: -300, Top: 200, Bottom: 1000},
			windows.Rect{Right: 2200, Bottom: 1350}, -1920, 40},
	} {
		if x, y := pickerOrigin(tc.host, tc.dialog, work); x != tc.x || y != tc.y {
			t.Errorf("%s: got (%d,%d), want (%d,%d)", tc.name, x, y, tc.x, tc.y)
		}
	}
}

func TestPickerThreadDPI(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	user32 := windows.NewLazySystemDLL("user32.dll")
	getDPI := user32.NewProc("GetThreadDpiAwarenessContext")
	equal := user32.NewProc("AreDpiAwarenessContextsEqual")
	before, _, _ := getDPI.Call()
	leave := enterPickerThread()
	during, _, _ := getDPI.Call()
	leave()
	after, _, _ := getDPI.Call()
	if ok, _, _ := equal.Call(during, ^uintptr(3)); ok == 0 {
		t.Error("picker did not enable PerMonitorV2")
	}
	if ok, _, _ := equal.Call(before, after); ok == 0 {
		t.Error("picker changed the calling thread's DPI awareness")
	}
}
