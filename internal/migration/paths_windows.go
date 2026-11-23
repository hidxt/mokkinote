package migration

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"golang.org/x/sys/windows"
)

func isReparsePoint(info os.FileInfo) bool {
	attributes, ok := info.Sys().(*syscall.Win32FileAttributeData)
	return ok && attributes.FileAttributes&syscall.FILE_ATTRIBUTE_REPARSE_POINT != 0
}

func syncDirectory(*os.Root, string) error { return nil }

func resolvePath(path string) (string, error) {
	resolved, err := filepath.EvalSymlinks(path)
	if !errors.Is(err, os.ErrPermission) {
		return resolved, err
	}
	// EvalSymlinks normalizes each ancestor's spelling using directory enumeration.
	// A restricted token can resolve the same local path directly by its open handle.
	ptr, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return "", err
	}
	h, err := windows.CreateFile(ptr, windows.FILE_READ_ATTRIBUTES, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		nil, windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS|windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err != nil {
		return "", err
	}
	defer windows.CloseHandle(h)
	buf := make([]uint16, 32768)
	n, err := windows.GetFinalPathNameByHandle(h, &buf[0], uint32(len(buf)), 0)
	if err != nil {
		return "", err
	}
	if n >= uint32(len(buf)) {
		return "", ErrUnsafePath
	}
	resolved = windows.UTF16ToString(buf[:n])
	resolved = strings.TrimPrefix(resolved, `\\?\`)
	if !filepath.IsAbs(resolved) || len(filepath.VolumeName(resolved)) != 2 {
		return "", ErrUnsafePath
	}
	return filepath.Clean(resolved), nil
}
