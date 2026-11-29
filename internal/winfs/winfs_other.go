//go:build !windows

package winfs

import (
	"fmt"
	"os"
)

// Link stands in for a junction with a symbolic link.
func Link(link, target string) error { return os.Symlink(target, link) }

func Unlink(link string) error {
	info, err := os.Lstat(link)
	if err != nil {
		return err
	}
	if info.Mode()&os.ModeSymlink == 0 {
		return fmt.Errorf("%q is not a link", link)
	}
	return os.Remove(link)
}

// WriteLocked is always false here: only Windows refuses a writer because
// another process has the file open.
func WriteLocked(string) (bool, error) { return false, nil }

func PruneLocked(string) (bool, error) { return false, nil }

func HoldRead(string) (func(), error) { return func() {}, nil }

func JunctionTarget(path string) (string, error) {
	info, err := os.Lstat(path)
	if err != nil || info.Mode()&os.ModeSymlink == 0 {
		return "", err
	}
	return os.Readlink(path)
}
