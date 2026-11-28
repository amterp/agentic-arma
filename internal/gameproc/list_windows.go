package gameproc

import (
	"errors"
	"fmt"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

// List returns every process named like the game's executable whose image
// and owner this user may read. One that cannot be read belongs to someone
// else or has just exited, and is left out.
func List() ([]Process, error) {
	snapshot, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return nil, fmt.Errorf("list game processes: %w", err)
	}
	defer windows.CloseHandle(snapshot)
	var entry windows.ProcessEntry32
	entry.Size = uint32(unsafe.Sizeof(entry))
	var found []Process
	for err = windows.Process32First(snapshot, &entry); err == nil; err = windows.Process32Next(snapshot, &entry) {
		if !strings.EqualFold(windows.UTF16ToString(entry.ExeFile[:]), ExecutableName) {
			continue
		}
		handle, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, entry.ProcessID)
		if err != nil {
			continue
		}
		process, err := Describe(handle, entry.ProcessID)
		_ = windows.CloseHandle(handle)
		if err == nil {
			found = append(found, process)
		}
	}
	if !errors.Is(err, windows.ERROR_NO_MORE_FILES) {
		return nil, fmt.Errorf("list game processes: %w", err)
	}
	return found, nil
}

// Describe reads a process's identity through an open handle, so the answer
// holds for as long as the caller keeps the handle.
func Describe(handle windows.Handle, pid uint32) (Process, error) {
	process := Process{PID: pid}
	buffer := make([]uint16, windows.MAX_LONG_PATH)
	size := uint32(len(buffer))
	if err := windows.QueryFullProcessImageName(handle, 0, &buffer[0], &size); err != nil {
		return process, err
	}
	process.Image = windows.UTF16ToString(buffer[:size])
	var created, exited, kernel, user windows.Filetime
	if err := windows.GetProcessTimes(handle, &created, &exited, &kernel, &user); err != nil {
		return process, err
	}
	process.CreatedTicks = uint64(created.HighDateTime)<<32 | uint64(created.LowDateTime)
	if err := windows.ProcessIdToSessionId(pid, &process.Session); err != nil {
		return process, err
	}
	var token windows.Token
	if err := windows.OpenProcessToken(handle, windows.TOKEN_QUERY, &token); err != nil {
		return process, err
	}
	defer token.Close()
	owner, err := token.GetTokenUser()
	if err != nil {
		return process, err
	}
	process.OwnerSID = owner.User.Sid.String()
	return process, nil
}
