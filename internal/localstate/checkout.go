package localstate

import (
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// GitCheckout returns the git checkout that contains dir, if any. A store of
// the user's own data refuses such a directory, so a commit can never pick
// that data up.
func GitCheckout(dir string) (string, bool) {
	for parent := dir; ; parent = filepath.Dir(parent) {
		if hasGitMetadata(filepath.Join(parent, ".git")) {
			return parent, true
		}
		if parent == filepath.Dir(parent) {
			return "", false
		}
	}
}

func hasGitMetadata(marker string) bool {
	info, err := os.Lstat(marker)
	if err != nil {
		return errors.Is(err, fs.ErrPermission)
	}
	if info.IsDir() {
		head, err := os.Lstat(filepath.Join(marker, "HEAD"))
		if err != nil {
			return errors.Is(err, fs.ErrPermission)
		}
		return head.Mode().IsRegular() || head.Mode()&os.ModeSymlink != 0
	}
	// Keep the guard for symlinks and Windows junctions without following them.
	if info.Mode()&(os.ModeSymlink|os.ModeIrregular) != 0 {
		return true
	}
	if !info.Mode().IsRegular() {
		return false
	}
	file, err := os.Open(marker)
	if err != nil {
		return errors.Is(err, fs.ErrPermission)
	}
	defer file.Close()
	const maxGitFileBytes = 1 << 20
	body, err := io.ReadAll(io.LimitReader(file, maxGitFileBytes+1))
	if err != nil {
		return errors.Is(err, fs.ErrPermission)
	}
	// A gitfile can point outside the checkout. Its contents are enough
	// to protect the working tree, so there is no need to open that path.
	gitDir, ok := strings.CutPrefix(strings.TrimRight(string(body), "\r\n"), "gitdir: ")
	return len(body) <= maxGitFileBytes && ok && gitDir != "" && !strings.ContainsRune(gitDir, 0)
}
