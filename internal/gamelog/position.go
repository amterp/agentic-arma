package gamelog

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
)

// End is the newest report in a profile directory and its size, which is
// where anything the game logs from now on will start.
func End(profileDir string) (file string, sizeBytes int64, err error) {
	profileDir, err = filepath.Abs(profileDir)
	if err != nil {
		return "", 0, err
	}
	root, err := os.OpenRoot(profileDir)
	if errors.Is(err, fs.ErrNotExist) {
		return "", 0, noReport(profileDir, "")
	}
	if err != nil {
		return "", 0, err
	}
	defer root.Close()
	current, err := selectReport(root, "")
	if err != nil {
		return "", 0, err
	}
	defer current.file.Close()
	return current.name, current.info.Size(), nil
}
