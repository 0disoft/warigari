package httpui

import (
	"context"
	"fmt"
	"runtime"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	ole32DLL                    = windows.NewLazySystemDLL("ole32.dll")
	shell32DLL                  = windows.NewLazySystemDLL("shell32.dll")
	procCoCreateInstance        = ole32DLL.NewProc("CoCreateInstance")
	procCoTaskMemFree           = ole32DLL.NewProc("CoTaskMemFree")
	procSHCreateItemFromParsing = shell32DLL.NewProc("SHCreateItemFromParsingName")
	clsidFileOpenDialog         = windows.GUID{Data1: 0xDC1C5A9C, Data2: 0xE88A, Data3: 0x4DDE, Data4: [8]byte{0xA5, 0xA1, 0x60, 0xF8, 0x2A, 0x20, 0xAE, 0xF7}}
	iidFileOpenDialog           = windows.GUID{Data1: 0xD57C7288, Data2: 0xD4AD, Data3: 0x4768, Data4: [8]byte{0xBE, 0x02, 0x9D, 0x96, 0x95, 0x32, 0xD9, 0x60}}
	iidShellItem                = windows.GUID{Data1: 0x43826D1E, Data2: 0xE718, Data3: 0x42EE, Data4: [8]byte{0xBC, 0x55, 0xA1, 0xE2, 0x61, 0xC3, 0x7B, 0xFE}}
)

const (
	clsctxInprocServer    = 0x1
	fosPickFolders        = 0x20
	fosForceFileSystem    = 0x40
	fosPathMustExist      = 0x800
	sigdnFileSysPath      = 0x80058000
	hresultErrorCancelled = 0x800704C7
)

type comObject struct {
	vtbl *uintptr
}

func (o *comObject) method(index uintptr) uintptr {
	return *(*uintptr)(unsafe.Add(unsafe.Pointer(o.vtbl), index*unsafe.Sizeof(uintptr(0))))
}

func (o *comObject) release() {
	if o != nil {
		_, _, _ = syscall.SyscallN(o.method(2), uintptr(unsafe.Pointer(o)))
	}
}

func selectWorkspaceFolder(ctx context.Context, initial string) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	type result struct {
		path string
		err  error
	}
	done := make(chan result, 1)
	go func() {
		path, err := showModernFolderDialog(initial)
		done <- result{path: path, err: err}
	}()
	select {
	case <-ctx.Done():
		return "", ctx.Err()
	case out := <-done:
		return out.path, out.err
	}
}

func showModernFolderDialog(initial string) (string, error) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	err := windows.CoInitializeEx(0, windows.COINIT_APARTMENTTHREADED|windows.COINIT_DISABLE_OLE1DDE)
	if err != nil && err != syscall.Errno(windows.S_FALSE) {
		return "", err
	}
	defer windows.CoUninitialize()

	var dialog *comObject
	hr, _, _ := procCoCreateInstance.Call(
		uintptr(unsafe.Pointer(&clsidFileOpenDialog)),
		0,
		clsctxInprocServer,
		uintptr(unsafe.Pointer(&iidFileOpenDialog)),
		uintptr(unsafe.Pointer(&dialog)),
	)
	if int32(hr) < 0 || dialog == nil {
		return "", fmt.Errorf("create file open dialog: 0x%x", uint32(hr))
	}
	defer dialog.release()

	var options uint32
	hr, _, _ = syscall.SyscallN(dialog.method(10), uintptr(unsafe.Pointer(dialog)), uintptr(unsafe.Pointer(&options)))
	if int32(hr) < 0 {
		return "", fmt.Errorf("read folder dialog options: 0x%x", uint32(hr))
	}
	options |= fosPickFolders | fosForceFileSystem | fosPathMustExist
	hr, _, _ = syscall.SyscallN(dialog.method(9), uintptr(unsafe.Pointer(dialog)), uintptr(options))
	if int32(hr) < 0 {
		return "", fmt.Errorf("set folder dialog options: 0x%x", uint32(hr))
	}

	if initial != "" {
		if utf16Path, convErr := windows.UTF16PtrFromString(initial); convErr == nil {
			var initialItem *comObject
			shr, _, _ := procSHCreateItemFromParsing.Call(
				uintptr(unsafe.Pointer(utf16Path)),
				0,
				uintptr(unsafe.Pointer(&iidShellItem)),
				uintptr(unsafe.Pointer(&initialItem)),
			)
			if int32(shr) >= 0 && initialItem != nil {
				_, _, _ = syscall.SyscallN(dialog.method(12), uintptr(unsafe.Pointer(dialog)), uintptr(unsafe.Pointer(initialItem)))
				initialItem.release()
			}
		}
	}

	hr, _, _ = syscall.SyscallN(dialog.method(3), uintptr(unsafe.Pointer(dialog)), 0)
	if uint32(hr) == hresultErrorCancelled {
		return "", nil
	}
	if int32(hr) < 0 {
		return "", fmt.Errorf("show folder dialog: 0x%x", uint32(hr))
	}

	var item *comObject
	hr, _, _ = syscall.SyscallN(dialog.method(20), uintptr(unsafe.Pointer(dialog)), uintptr(unsafe.Pointer(&item)))
	if int32(hr) < 0 || item == nil {
		return "", fmt.Errorf("read selected folder: 0x%x", uint32(hr))
	}
	defer item.release()

	var namePtr *uint16
	hr, _, _ = syscall.SyscallN(item.method(5), uintptr(unsafe.Pointer(item)), sigdnFileSysPath, uintptr(unsafe.Pointer(&namePtr)))
	if int32(hr) < 0 || namePtr == nil {
		return "", fmt.Errorf("read folder path: 0x%x", uint32(hr))
	}
	defer procCoTaskMemFree.Call(uintptr(unsafe.Pointer(namePtr)))

	return windows.UTF16PtrToString(namePtr), nil
}
