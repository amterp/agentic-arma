package localstate

import (
	"os"
	"path/filepath"
)

// GitCheckout returns the git checkout that contains dir, if any. A store of
// the user's own data refuses such a directory, so a commit can never pick
// that data up.
func GitCheckout(dir string) (string, bool) {
	for parent := dir; ; parent = filepath.Dir(parent) {
		if _, err := os.Lstat(filepath.Join(parent, ".git")); err == nil {
			return parent, true
		}
		if parent == filepath.Dir(parent) {
			return "", false
		}
	}
}
