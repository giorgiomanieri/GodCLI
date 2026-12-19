package workspace

import (
	"io/fs"
	"path/filepath"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

func hiddenAttr(fi fs.FileInfo) bool {
	if d, ok := fi.Sys().(*syscall.Win32FileAttributeData); ok {
		return d.FileAttributes&windows.FILE_ATTRIBUTE_HIDDEN != 0
	}
	return false
}

// shFileOpStruct is SHFILEOPSTRUCTW (natural alignment on 64-bit Windows).
type shFileOpStruct struct {
	hwnd                  uintptr
	wFunc                 uint32
	pFrom                 *uint16
	pTo                   *uint16
	fFlags                uint16
	fAnyOperationsAborted int32
	hNameMappings         uintptr
	lpszProgressTitle     *uint16
}

var (
	shell32         = windows.NewLazySystemDLL("shell32.dll")
	shFileOperation = shell32.NewProc("SHFileOperationW")
	kernel32        = windows.NewLazySystemDLL("kernel32.dll")
	getDriveType    = kernel32.NewProc("GetDriveTypeW")
)

const (
	foDelete         = 3
	fofSilent        = 0x0004
	fofNoConfirm     = 0x0010
	fofAllowUndo     = 0x0040
	fofNoErrorUI     = 0x0400
	fofNoConfirmMkdr = 0x0200
	driveFixed       = 3
)

func trashFunc() func(string) error {
	if shFileOperation.Find() != nil || unsafe.Sizeof(uintptr(0)) != 8 {
		return nil
	}
	return moveToTrash
}

// moveToTrash sends a file or folder to the Recycle Bin, only on a fixed
// drive (elsewhere Windows would delete it for good without asking).
func moveToTrash(p string) error {
	vol := filepath.VolumeName(p)
	if vol == "" || isUNC(vol) {
		return ErrNoTrash
	}
	v, _ := windows.UTF16PtrFromString(vol + `\`)
	if t, _, _ := getDriveType.Call(uintptr(unsafe.Pointer(v))); t != driveFixed {
		return ErrNoTrash
	}
	// pFrom is a list ending with two NULs.
	from, err := windows.UTF16FromString(p)
	if err != nil {
		return err
	}
	from = append(from, 0)
	op := shFileOpStruct{wFunc: foDelete, pFrom: &from[0], fFlags: fofAllowUndo | fofNoConfirm | fofSilent | fofNoErrorUI | fofNoConfirmMkdr}
	r, _, _ := shFileOperation.Call(uintptr(unsafe.Pointer(&op)))
	if r != 0 || op.fAnyOperationsAborted != 0 {
		return &fs.PathError{Op: "trash", Path: filepath.Base(p), Err: syscall.Errno(r)}
	}
	return nil
}
