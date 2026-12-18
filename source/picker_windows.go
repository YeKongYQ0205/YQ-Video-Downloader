//go:build windows

package main

import (
	"os"
	"path/filepath"
	"runtime"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

// COM vtable prefixes from ShObjIdl_core.h. Only the methods used here
// are named. Keep the unused slots in their original order.
type fileOpenDialog struct {
	vt *struct {
		_          [2]uintptr
		release    uintptr
		show       uintptr
		_          [5]uintptr
		setOptions uintptr
		getOptions uintptr
		_          uintptr
		setFolder  uintptr
		_          [4]uintptr
		setTitle   uintptr
		_          [2]uintptr
		getResult  uintptr
	}
}

type shellItem struct {
	vt *struct {
		_              [2]uintptr
		release        uintptr
		_              [2]uintptr
		getDisplayName uintptr
	}
}

// Initial placement is best-effort. A disconnected drive or a default
// download directory that hasn't been created yet must not block selection.
func (d *fileOpenDialog) setInitialFolder(path string) {
	if !filepath.IsAbs(path) {
		return
	}
	for {
		if info, err := os.Stat(path); err == nil && info.IsDir() {
			break
		}
		parent := filepath.Dir(path)
		if parent == path {
			return
		}
		path = parent
	}
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return
	}
	iid, _ := windows.GUIDFromString("{43826D1E-E718-42EE-BC55-A1E261C37BFE}") // IShellItem
	createItem := windows.NewLazySystemDLL("shell32.dll").NewProc("SHCreateItemFromParsingName")
	var item *shellItem
	hr, _, _ := createItem.Call(uintptr(unsafe.Pointer(name)), 0, uintptr(unsafe.Pointer(&iid)), uintptr(unsafe.Pointer(&item)))
	if int32(hr) >= 0 {
		defer syscall.SyscallN(item.vt.release, uintptr(unsafe.Pointer(item)))
		syscall.SyscallN(d.vt.setFolder, uintptr(unsafe.Pointer(d)), uintptr(unsafe.Pointer(item)))
	}
}

// The desktop passes its own top-level window. Never substitute the current
// foreground window if the supplied HWND has closed or has been reused.
func validPickerOwner(owner uintptr) bool {
	hwnd := windows.HWND(owner)
	if owner == 0 {
		return false
	}
	var pid uint32
	_, err := windows.GetWindowThreadProcessId(hwnd, &pid)
	return err == nil && pid != 0 && int(pid) == os.Getppid()
}

// The picker lives in a separate process from the DPI-aware WinForms host.
// Scope the override to this STA and restore it before returning the thread.
func enterPickerThread() func() {
	runtime.LockOSThread()
	const perMonitorV2 = ^uintptr(3) // DPI_AWARENESS_CONTEXT_PER_MONITOR_AWARE_V2 (-4)
	setDPI := pickerUser32.NewProc("SetThreadDpiAwarenessContext")
	previous, _, _ := setDPI.Call(perMonitorV2)
	return func() {
		if previous != 0 {
			setDPI.Call(previous)
		}
		runtime.UnlockOSThread()
	}
}

func pickFolder(initial string, owner uintptr) (string, error) {
	if !validPickerOwner(owner) {
		return "", windows.ERROR_INVALID_WINDOW_HANDLE
	}
	leave := enterPickerThread()
	defer leave()
	// x/sys reports S_FALSE as an error, but it also needs CoUninitialize.
	err := windows.CoInitializeEx(0, windows.COINIT_APARTMENTTHREADED|windows.COINIT_DISABLE_OLE1DDE)
	if err != nil && err != syscall.Errno(windows.S_FALSE) {
		return "", err
	}
	defer windows.CoUninitialize()

	clsid, _ := windows.GUIDFromString("{DC1C5A9C-E88A-4DDE-A5A1-60F82A20AEF7}") // FileOpenDialog
	iid, _ := windows.GUIDFromString("{D57C7288-D4AD-4768-BE02-9D969532D960}")   // IFileOpenDialog
	create := windows.NewLazySystemDLL("ole32.dll").NewProc("CoCreateInstance")
	var dialog *fileOpenDialog
	hr, _, _ := create.Call(uintptr(unsafe.Pointer(&clsid)), 0, windows.CLSCTX_INPROC_SERVER,
		uintptr(unsafe.Pointer(&iid)), uintptr(unsafe.Pointer(&dialog)))
	if int32(hr) < 0 {
		return "", syscall.Errno(uint32(hr))
	}
	defer syscall.SyscallN(dialog.vt.release, uintptr(unsafe.Pointer(dialog)))

	const (
		pickFolders     = 0x20
		forceFileSystem = 0x40
		pathMustExist   = 0x800
		dontAddToRecent = 0x02000000
	)
	var options uint32
	hr, _, _ = syscall.SyscallN(dialog.vt.getOptions, uintptr(unsafe.Pointer(dialog)), uintptr(unsafe.Pointer(&options)))
	if int32(hr) < 0 {
		return "", syscall.Errno(uint32(hr))
	}
	options |= pickFolders | forceFileSystem | pathMustExist | dontAddToRecent
	hr, _, _ = syscall.SyscallN(dialog.vt.setOptions, uintptr(unsafe.Pointer(dialog)), uintptr(options))
	if int32(hr) < 0 {
		return "", syscall.Errno(uint32(hr))
	}
	title, _ := windows.UTF16PtrFromString(pickerTitle)
	syscall.SyscallN(dialog.vt.setTitle, uintptr(unsafe.Pointer(dialog)), uintptr(unsafe.Pointer(title)))
	dialog.setInitialFolder(initial)
	// Resolving a disconnected initial directory can take time.
	if !validPickerOwner(owner) {
		return "", windows.ERROR_INVALID_WINDOW_HANDLE
	}
	hr = dialog.showOwned(owner)
	if uint32(hr) == 0x800704c7 { // HRESULT_FROM_WIN32(ERROR_CANCELLED)
		return "", nil
	}
	if int32(hr) < 0 {
		return "", syscall.Errno(uint32(hr))
	}

	var result *shellItem
	hr, _, _ = syscall.SyscallN(dialog.vt.getResult, uintptr(unsafe.Pointer(dialog)), uintptr(unsafe.Pointer(&result)))
	if int32(hr) < 0 {
		return "", syscall.Errno(uint32(hr))
	}
	defer syscall.SyscallN(result.vt.release, uintptr(unsafe.Pointer(result)))
	const sigdnFileSysPath = 0x80058000
	var path *uint16
	hr, _, _ = syscall.SyscallN(result.vt.getDisplayName, uintptr(unsafe.Pointer(result)), sigdnFileSysPath, uintptr(unsafe.Pointer(&path)))
	if int32(hr) < 0 {
		return "", syscall.Errno(uint32(hr))
	}
	defer windows.CoTaskMemFree(unsafe.Pointer(path))
	return windows.UTF16PtrToString(path), nil
}
