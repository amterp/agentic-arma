package winfs

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	mountPointTag      = 0xA0000003
	setReparsePoint    = 0x000900A4
	mountPointHeader   = 8 // tag, data length, reserved
	mountPointNameInfo = 8 // two offsets and two lengths
)

// Link makes link a directory junction to target, an existing directory.
func Link(link, target string) error {
	target, err := filepath.Abs(target)
	if err != nil {
		return err
	}
	if info, err := os.Stat(target); err != nil || !info.IsDir() {
		return fmt.Errorf("junction target %q is not a directory", target)
	}
	substitute, err := windows.UTF16FromString(`\??\` + target)
	if err != nil {
		return err
	}
	printed, err := windows.UTF16FromString(target)
	if err != nil {
		return err
	}
	names := append(append([]uint16{}, substitute...), printed...)
	buffer := make([]byte, mountPointHeader+mountPointNameInfo+2*len(names))
	put16 := func(offset int, value int) { buffer[offset], buffer[offset+1] = byte(value), byte(value>>8) }
	buffer[0], buffer[1], buffer[2], buffer[3] = byte(mountPointTag&0xFF), byte(mountPointTag>>8&0xFF), byte(mountPointTag>>16&0xFF), byte(mountPointTag>>24&0xFF)
	put16(4, mountPointNameInfo+2*len(names))
	put16(8, 0)
	put16(10, 2*(len(substitute)-1))
	put16(12, 2*len(substitute))
	put16(14, 2*(len(printed)-1))
	for i, unit := range names {
		put16(mountPointHeader+mountPointNameInfo+2*i, int(unit))
	}

	if err := os.Mkdir(link, 0700); err != nil {
		return err
	}
	name, err := windows.UTF16PtrFromString(link)
	if err == nil {
		var handle windows.Handle
		handle, err = windows.CreateFile(name, windows.GENERIC_WRITE, 0, nil, windows.OPEN_EXISTING,
			windows.FILE_FLAG_OPEN_REPARSE_POINT|windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
		if err == nil {
			var returned uint32
			err = windows.DeviceIoControl(handle, setReparsePoint, (*byte)(unsafe.Pointer(&buffer[0])), uint32(len(buffer)), nil, 0, &returned, nil)
			_ = windows.CloseHandle(handle)
		}
	}
	if err != nil {
		_ = os.Remove(link)
		return fmt.Errorf("make junction %q: %w", link, err)
	}
	return nil
}

// Unlink removes a junction and leaves the directory it points to alone.
// It refuses anything that is not a junction or link.
func Unlink(link string) error {
	name, err := windows.UTF16PtrFromString(link)
	if err != nil {
		return err
	}
	attributes, err := windows.GetFileAttributes(name)
	if err != nil {
		return err
	}
	if attributes&windows.FILE_ATTRIBUTE_REPARSE_POINT == 0 {
		return fmt.Errorf("%q is not a junction", link)
	}
	return windows.RemoveDirectory(name)
}

// WriteLocked reports whether another process holds the file open in a way
// that refuses writers, as the game does with every mission file it read.
func WriteLocked(path string) (bool, error) {
	return shareLocked(path, windows.GENERIC_WRITE)
}

func PruneLocked(path string) (bool, error) {
	return shareLocked(path, windows.GENERIC_WRITE|windows.DELETE)
}

func HoldRead(path string) (func(), error) {
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return nil, err
	}
	handle, err := windows.CreateFile(name, windows.GENERIC_READ, windows.FILE_SHARE_READ, nil, windows.OPEN_EXISTING, 0, 0)
	if err != nil {
		return nil, err
	}
	return func() { _ = windows.CloseHandle(handle) }, nil
}

func shareLocked(path string, access uint32) (bool, error) {
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return false, err
	}
	handle, err := windows.CreateFile(name, access,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, nil, windows.OPEN_EXISTING, 0, 0)
	if errors.Is(err, windows.ERROR_SHARING_VIOLATION) {
		return true, nil
	}
	if err != nil {
		return false, err
	}
	return false, windows.CloseHandle(handle)
}

func JunctionTarget(path string) (string, error) {
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return "", err
	}
	var data windows.Win32finddata
	handle, err := windows.FindFirstFile(name, &data)
	if err != nil {
		return "", err
	}
	_ = windows.FindClose(handle)
	if data.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT == 0 || data.Reserved0 != mountPointTag {
		return "", nil
	}
	return os.Readlink(path)
}
