//go:build !windows

package migration

import (
	"errors"
	"os"
	"path/filepath"
)

func isReparsePoint(os.FileInfo) bool { return false }

func resolvePath(path string) (string, error) { return filepath.EvalSymlinks(path) }

func syncDirectory(root *os.Root, name string) error {
	f, err := root.Open(name)
	if err != nil {
		return err
	}
	return errors.Join(f.Sync(), f.Close())
}
