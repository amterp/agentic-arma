//go:build unix

package gamelog

import (
	"fmt"
	"os"

	"golang.org/x/sys/unix"
)

func fileIdentity(file *os.File) (string, error) {
	var stat unix.Stat_t
	if err := unix.Fstat(int(file.Fd()), &stat); err != nil {
		return "", err
	}
	return fmt.Sprintf("%x:%x", stat.Dev, stat.Ino), nil
}
