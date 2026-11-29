package localstate

import (
	"errors"
	"os"

	"golang.org/x/sys/windows"
)

func Lock(file *os.File) error {
	var overlapped windows.Overlapped
	err := windows.LockFileEx(windows.Handle(file.Fd()), windows.LOCKFILE_EXCLUSIVE_LOCK|
		windows.LOCKFILE_FAIL_IMMEDIATELY, 0, 1, 0, &overlapped)
	if errors.Is(err, windows.ERROR_LOCK_VIOLATION) {
		return ErrLocked
	}
	return err
}

func AppData() (string, error) {
	return windows.KnownFolderPath(windows.FOLDERID_LocalAppData, 0)
}

// Documents is the user's Documents folder, wherever it has been moved.
func Documents() (string, error) {
	return windows.KnownFolderPath(windows.FOLDERID_Documents, 0)
}
