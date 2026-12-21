package desktop

import (
	"os"
	"path/filepath"
	"runtime"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	clsidFileOpenDialog = windows.GUID{Data1: 0xDC1C5A9C, Data2: 0xE88A, Data3: 0x4DDE, Data4: [8]byte{0xA5, 0xA1, 0x60, 0xF8, 0x2A, 0x20, 0xAE, 0xF7}}
	iidFileOpenDialog   = windows.GUID{Data1: 0xD57C7288, Data2: 0xD4AD, Data3: 0x4768, Data4: [8]byte{0xBE, 0x02, 0x9D, 0x96, 0x95, 0x32, 0xD9, 0x60}}
	iidShellItem        = windows.GUID{Data1: 0x43826D1E, Data2: 0xE718, Data3: 0x42EE, Data4: [8]byte{0xBC, 0x55, 0xA1, 0xE2, 0x61, 0xC3, 0x7B, 0xFE}}

	shell32                         = windows.NewLazySystemDLL("shell32.dll")
	procSHCreateItemFromParsingName = shell32.NewProc("SHCreateItemFromParsingName")
	procGetForegroundWindow         = windows.NewLazySystemDLL("user32.dll").NewProc("GetForegroundWindow")
)

const (
	fosPickFolders     = 0x20
	fosForceFileSystem = 0x40
	sigdnFileSysPath   = 0x80058000
	hresultCancelled   = 0x800704C7
)

// pickFolder shows Windows' "choose a folder" window, over the window in front (GodCLI's), opened
// at start when it exists. It returns "" when the person cancels.
func pickFolder(start string) (string, error) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if err := windows.CoInitializeEx(0, windows.COINIT_APARTMENTTHREADED); err == nil {
		defer windows.CoUninitialize()
	}
	var dlg unsafe.Pointer
	r, _, _ := procCoCreateInstance.Call(uintptr(unsafe.Pointer(&clsidFileOpenDialog)), 0, 1, /* CLSCTX_INPROC_SERVER */
		uintptr(unsafe.Pointer(&iidFileOpenDialog)), uintptr(unsafe.Pointer(&dlg)))
	if err := hresult(r, "CoCreateInstance"); err != nil {
		return "", err
	}
	defer comCall(dlg, 2) // Release
	// IFileDialog: 3 Show, 9 SetOptions, 10 GetOptions, 12 SetFolder, 17 SetTitle, 20 GetResult.
	var opts uint32
	comCall(dlg, 10, uintptr(unsafe.Pointer(&opts)))
	if err := hresult(comCall(dlg, 9, uintptr(opts|fosPickFolders|fosForceFileSystem)), "SetOptions"); err != nil {
		return "", err
	}
	if start != "" && filepath.IsAbs(start) {
		if info, err := os.Stat(start); err == nil && info.IsDir() {
			p, _ := windows.UTF16PtrFromString(filepath.Clean(start))
			var item unsafe.Pointer
			r, _, _ := procSHCreateItemFromParsingName.Call(uintptr(unsafe.Pointer(p)), 0, uintptr(unsafe.Pointer(&iidShellItem)), uintptr(unsafe.Pointer(&item)))
			if int32(r) >= 0 && item != nil {
				comCall(dlg, 12, uintptr(item))
				comCall(item, 2)
			}
			runtime.KeepAlive(p)
		}
	}
	owner, _, _ := procGetForegroundWindow.Call()
	if r := comCall(dlg, 3, owner); uint32(r) == hresultCancelled {
		return "", nil
	} else if err := hresult(r, "Show"); err != nil {
		return "", err
	}
	var item unsafe.Pointer
	if err := hresult(comCall(dlg, 20, uintptr(unsafe.Pointer(&item))), "GetResult"); err != nil {
		return "", err
	}
	defer comCall(item, 2)
	var name *uint16
	if err := hresult(comCall(item, 5, sigdnFileSysPath, uintptr(unsafe.Pointer(&name))), "GetDisplayName"); err != nil {
		return "", err
	}
	defer windows.CoTaskMemFree(unsafe.Pointer(name))
	return windows.UTF16PtrToString(name), nil
}
