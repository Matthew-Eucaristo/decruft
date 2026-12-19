//go:build windows && (amd64 || arm64)

package trash

import (
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

func init() { Name = "Recycle Bin" }

var shFileOperation = windows.NewLazySystemDLL("shell32.dll").NewProc("SHFileOperationW")

// shFileOpStruct is SHFILEOPSTRUCTW with 64-bit (natural) alignment.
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

const (
	foDelete           = 0x3
	fofSilent          = 0x4
	fofNoConfirmation  = 0x10
	fofAllowUndo       = 0x40
	fofNoErrorUI       = 0x400
	fofWantNukeWarning = 0x4000 // ask before deleting anything that cannot be recycled
	fofNoConnected     = 0x2000 // never take "X_files" along with "X.htm"
	recycleOverhead    = 60     // C:\$Recycle.Bin\<SID>\$Rxxxxxx adds about this much to every path
	driveFixed         = 3
	maxPath            = 260
)

// moveToTrash sends path to the Recycle Bin, so it can be restored from there.
// Only fixed drives have a Recycle Bin; elsewhere use --permanent. If Windows
// would delete instead of recycling (e.g. the item is larger than the bin),
// it asks first.
func moveToTrash(path string) error {
	if err := checkRecyclePath(path); err != nil {
		return err
	}
	from, err := windows.UTF16FromString(path)
	if err != nil {
		return err
	}
	from = append(from, 0) // the list is double-NUL terminated
	op := shFileOpStruct{
		wFunc:  foDelete,
		pFrom:  &from[0],
		fFlags: fofSilent | fofNoConfirmation | fofAllowUndo | fofNoErrorUI | fofWantNukeWarning | fofNoConnected,
	}
	r, _, _ := shFileOperation.Call(uintptr(unsafe.Pointer(&op)))
	runtime.KeepAlive(from)
	if r != 0 {
		return fmt.Errorf("move to Recycle Bin: error 0x%x", r)
	}
	if op.fAnyOperationsAborted != 0 {
		return errors.New("move to Recycle Bin was cancelled")
	}
	return nil
}

func checkRecyclePath(path string) error {
	if !filepath.IsAbs(path) || len(filepath.VolumeName(path)) != 2 || filepath.Clean(path) != path || len(path) <= 3 || strings.ContainsAny(path[2:], "*?:") {
		return errors.New("expected an absolute local path below the drive root")
	}
	if len(path)+recycleOverhead >= maxPath {
		return errors.New("path too long for the Recycle Bin")
	}
	root, err := windows.UTF16PtrFromString(filepath.VolumeName(path) + `\`)
	if err != nil {
		return err
	}
	if windows.GetDriveType(root) != driveFixed {
		return errors.New("the Recycle Bin is only available on fixed drives; use --permanent")
	}
	if err := filepath.WalkDir(path, checkRecycleEntry); err != nil {
		return fmt.Errorf("cannot verify Recycle Bin move: %w", err)
	}
	return nil
}

func checkRecycleEntry(path string, entry fs.DirEntry, err error) error {
	if err != nil {
		return err
	}
	if len(path)+recycleOverhead >= maxPath {
		return fmt.Errorf("%s is too long for the Recycle Bin", path)
	}
	info, err := entry.Info()
	if err != nil {
		return err
	}
	data, ok := info.Sys().(*syscall.Win32FileAttributeData)
	if !ok || data.FileAttributes&syscall.FILE_ATTRIBUTE_REPARSE_POINT != 0 {
		return fmt.Errorf("cannot safely recycle a reparse point or unknown entry: %s", path)
	}
	return nil
}

// Dir is not a single folder here, so the trash is not measured.
func Dir(string) string { return "" }
