//go:build windows

package main

import (
	"sync"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

const pickerTitle = "选择视频保存位置"

var (
	pickerUser32    = windows.NewLazySystemDLL("user32.dll")
	pickerTimerProc = syscall.NewCallback(pickerShown)
	pickerTimers    sync.Map // Modal thread timer ID to desktop HWND.
)

// The Shell can set only a small icon late in initialization. Wait until
// Show's message loop has created the actual dialog on this locked STA.
func (d *fileOpenDialog) showOwned(owner uintptr) uintptr {
	timer, _, _ := pickerUser32.NewProc("SetTimer").Call(0, 0, 80, pickerTimerProc)
	if timer != 0 {
		pickerTimers.Store(timer, owner)
		defer stopPickerTimer(timer)
	}
	hr, _, _ := syscall.SyscallN(d.vt.show, uintptr(unsafe.Pointer(d)), owner)
	return hr
}

func stopPickerTimer(timer uintptr) {
	if _, ok := pickerTimers.LoadAndDelete(timer); ok {
		pickerUser32.NewProc("KillTimer").Call(0, timer)
	}
}

func pickerShown(_, _, timer, _ uintptr) uintptr {
	value, ok := pickerTimers.Load(timer)
	if !ok {
		return 0 // WM_TIMER queued before cancellation.
	}
	const gwEnabledPopup, gwOwner = 6, 4
	owner := value.(uintptr)
	// Prefer the active window on this modal STA. GW_ENABLEDPOPUP can
	// select an unrelated tooltip instead of the folder picker.
	getWindow := pickerUser32.NewProc("GetWindow")
	dialog, _, _ := pickerUser32.NewProc("GetActiveWindow").Call()
	if parent, _, _ := getWindow.Call(dialog, gwOwner); dialog == 0 || parent != owner {
		dialog, _, _ = getWindow.Call(owner, gwEnabledPopup)
	}
	hwnd := windows.HWND(dialog)
	tid, _ := windows.GetWindowThreadProcessId(hwnd, nil)
	if tid != windows.GetCurrentThreadId() || !windows.IsWindowVisible(hwnd) {
		return 0
	}
	var caption [64]uint16
	pickerUser32.NewProc("GetWindowTextW").Call(dialog, uintptr(unsafe.Pointer(&caption[0])), uintptr(len(caption)))
	if windows.UTF16ToString(caption[:]) != pickerTitle {
		return 0
	}
	stopPickerTimer(timer)
	positionPicker(owner, dialog)

	// Borrow the host's two YQ icons. A nonresponsive owner must never
	// prevent the user from interacting with or cancelling the dialog.
	const wmGetIcon, wmSetIcon, abortIfHung = 0x7f, 0x80, 2
	getIcon := func(kind uintptr) uintptr {
		var icon uintptr
		pickerUser32.NewProc("SendMessageTimeoutW").Call(owner, wmGetIcon, kind, 0, abortIfHung, 200, uintptr(unsafe.Pointer(&icon)))
		return icon
	}
	small, large := getIcon(0), getIcon(1)
	if small == 0 && large == 0 {
		return 0
	}
	if small == 0 {
		small = large
	}
	if large == 0 {
		large = small
	}
	send := pickerUser32.NewProc("SendMessageW")
	send.Call(dialog, wmSetIcon, 1, large)
	send.Call(dialog, wmSetIcon, 0, small)

	// Match the extension's caption frame. WM_GETICON alone does not
	// guarantee the icon is drawn. Keep this modal window off the taskbar.
	const gwlExStyle, dlgModalFrame, appWindow = ^uintptr(19), 0x1, 0x40000
	style, _, _ := pickerUser32.NewProc("GetWindowLongW").Call(dialog, gwlExStyle)
	if frame := style &^ (dlgModalFrame | appWindow); frame != style {
		pickerUser32.NewProc("SetWindowLongW").Call(dialog, gwlExStyle, frame)
		// SWP_FRAMECHANGED without activation, movement, resize or reordering.
		const refresh = 0x20 | 0x10 | 0x04 | 0x02 | 0x01
		pickerUser32.NewProc("SetWindowPos").Call(dialog, 0, 0, 0, 0, 0, refresh)
	}
	return 0
}

// Center on the actual owner even when Explorer remembers the last monitor.
// Stay within its work area without changing the user's chosen dialog size.
func pickerOrigin(host, dialog, work windows.Rect) (int32, int32) {
	center := func(start, end, length, lo, hi int32) int32 {
		return max(lo, min(start+(end-start-length)/2, hi-length))
	}
	return center(host.Left, host.Right, dialog.Right-dialog.Left, work.Left, work.Right),
		center(host.Top, host.Bottom, dialog.Bottom-dialog.Top, work.Top, work.Bottom)
}

func positionPicker(owner, popup uintptr) {
	var host, dialog windows.Rect
	var monitor struct {
		size       uint32
		area, work windows.Rect
		flags      uint32
	}
	monitor.size = uint32(unsafe.Sizeof(monitor))
	getRect := pickerUser32.NewProc("GetWindowRect")
	h, _, _ := getRect.Call(owner, uintptr(unsafe.Pointer(&host)))
	d, _, _ := getRect.Call(popup, uintptr(unsafe.Pointer(&dialog)))
	m, _, _ := pickerUser32.NewProc("MonitorFromWindow").Call(owner, 2) // MONITOR_DEFAULTTONEAREST
	ok, _, _ := pickerUser32.NewProc("GetMonitorInfoW").Call(m, uintptr(unsafe.Pointer(&monitor)))
	const noSize, noMove, noZOrder, noActivate = 1, 2, 4, 0x10
	flags := uintptr(noSize)
	var x, y int32
	if h != 0 && d != 0 && ok != 0 {
		x, y = pickerOrigin(host, dialog, monitor.work)
	} else {
		flags |= noMove
	}
	// If the user switched apps while a slow drive was being resolved, let
	// Windows keep the owned dialog above its parent without stealing focus.
	fg := uintptr(windows.GetForegroundWindow())
	if fg != owner && fg != popup {
		flags |= noActivate | noZOrder
	}
	pickerUser32.NewProc("SetWindowPos").Call(popup, 0, uintptr(x), uintptr(y), 0, 0, flags)
	if fg == owner {
		pickerUser32.NewProc("SetForegroundWindow").Call(popup)
	}
}
