//go:build unix

package localstate

import (
	"errors"
	"os"

	"golang.org/x/sys/unix"
)

func Lock(file *os.File) error {
	err := unix.Flock(int(file.Fd()), unix.LOCK_EX|unix.LOCK_NB)
	if errors.Is(err, unix.EWOULDBLOCK) {
		return ErrLocked
	}
	return err
}

func AppData() (string, error) {
	if dir := os.Getenv("LOCALAPPDATA"); dir != "" {
		return dir, nil
	}
	return "", errors.New("LOCALAPPDATA is unavailable")
}

func Documents() (string, error) {
	return "", errors.New("the player's own Arma 3 profile is in the Windows Documents folder, and this is not Windows")
}
