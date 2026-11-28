package client

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
	"unsafe"

	"github.com/amterp/agentic-arma/internal/bridge/transport"
	"github.com/amterp/agentic-arma/internal/bridge/winio"
	"golang.org/x/sys/windows"
)

func DialLocal(ctx context.Context, pid uint32) (transport.Conn, uint32, error) {
	if err := ctx.Err(); err != nil {
		return nil, 0, err
	}
	sid, err := winio.CurrentUser()
	if err != nil {
		return nil, 0, err
	}
	if pid == 0 {
		pid, err = discoverGame(ctx, sid)
		if err != nil {
			return nil, 0, err
		}
	}
	conn, err := dialPipe(ctx, pid, sid, sid)
	if !errors.Is(err, ErrBusy) {
		return conn, pid, err
	}
	// The previous client can have closed before the server disconnects its end.
	retry := time.NewTicker(5 * time.Millisecond)
	defer retry.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil, pid, ErrBusy
		case <-retry.C:
			conn, err := dialPipe(ctx, pid, sid, sid)
			if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
				return nil, pid, ErrBusy
			}
			if !errors.Is(err, ErrBusy) {
				return conn, pid, err
			}
		}
	}
}

func dialPipe(ctx context.Context, pid uint32, nameSID, ownerSID *windows.SID) (transport.Conn, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	path, err := windows.UTF16PtrFromString(winio.PipeName(nameSID, pid))
	if err != nil {
		return nil, err
	}
	handle, err := windows.CreateFile(path,
		windows.FILE_READ_DATA|windows.FILE_WRITE_DATA|windows.FILE_READ_ATTRIBUTES|windows.READ_CONTROL|windows.SYNCHRONIZE,
		0, nil, windows.OPEN_EXISTING,
		windows.FILE_FLAG_OVERLAPPED|windows.SECURITY_SQOS_PRESENT|windows.SECURITY_IDENTIFICATION, 0)
	switch {
	case errors.Is(err, windows.ERROR_PIPE_BUSY):
		return nil, ErrBusy
	case errors.Is(err, windows.ERROR_FILE_NOT_FOUND):
		return nil, ErrUnavailable
	case err != nil:
		return nil, fmt.Errorf("open game bridge pipe: %w", err)
	}
	if err := verifyPipe(handle, pid, ownerSID); err != nil {
		_ = windows.CloseHandle(handle)
		return nil, err
	}
	return winio.Stream{Handle: handle, Owned: true}, nil
}

func verifyPipe(handle windows.Handle, pid uint32, expected *windows.SID) error {
	descriptor, err := windows.GetSecurityInfo(handle, windows.SE_KERNEL_OBJECT, windows.OWNER_SECURITY_INFORMATION)
	if err != nil {
		return fmt.Errorf("read game bridge pipe owner: %w", err)
	}
	owner, _, err := descriptor.Owner()
	if err != nil {
		return fmt.Errorf("read game bridge pipe owner SID: %w", err)
	}
	if owner == nil || !owner.Equals(expected) {
		return errors.New("game bridge pipe owner differs from the current Windows user")
	}
	var actualPID uint32
	if err := windows.GetNamedPipeServerProcessId(handle, &actualPID); err != nil {
		return fmt.Errorf("read game bridge server PID: %w", err)
	}
	if actualPID != pid {
		return errors.New("game bridge pipe server PID differs from the selected PID")
	}
	return nil
}

func discoverGame(ctx context.Context, sid *windows.SID) (uint32, error) {
	snapshot, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return 0, fmt.Errorf("list game processes: %w", err)
	}
	defer windows.CloseHandle(snapshot)
	var entry windows.ProcessEntry32
	entry.Size = uint32(unsafe.Sizeof(entry))
	var pid uint32
	for err = windows.Process32First(snapshot, &entry); err == nil; err = windows.Process32Next(snapshot, &entry) {
		if err := ctx.Err(); err != nil {
			return 0, err
		}
		if !strings.EqualFold(windows.UTF16ToString(entry.ExeFile[:]), "arma3_x64.exe") ||
			!processOwnedBy(entry.ProcessID, sid) {
			continue
		}
		if pid != 0 {
			return 0, errors.New("multiple Arma 3 processes are running for this user; select one with --pid")
		}
		pid = entry.ProcessID
	}
	if !errors.Is(err, windows.ERROR_NO_MORE_FILES) {
		return 0, fmt.Errorf("list game processes: %w", err)
	}
	if pid == 0 {
		return 0, errors.New("no Arma 3 process is running for this Windows user")
	}
	return pid, nil
}

func processOwnedBy(pid uint32, expected *windows.SID) bool {
	process, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return false
	}
	defer windows.CloseHandle(process)
	var token windows.Token
	if err := windows.OpenProcessToken(process, windows.TOKEN_QUERY, &token); err != nil {
		return false
	}
	defer token.Close()
	user, err := token.GetTokenUser()
	return err == nil && user.User.Sid.Equals(expected)
}
