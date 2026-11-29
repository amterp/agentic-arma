package client

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/amterp/agentic-arma/internal/bridge/transport"
	"github.com/amterp/agentic-arma/internal/bridge/winio"
	"github.com/amterp/agentic-arma/internal/gameproc"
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
		processes, err := gameproc.List()
		if err != nil {
			return nil, 0, err
		}
		game, err := gameproc.Only(processes, sid.String())
		if errors.Is(err, gameproc.ErrNoGame) {
			return nil, 0, fmt.Errorf("%w: %w", ErrUnavailable, err)
		}
		if err != nil {
			return nil, 0, err
		}
		pid = game.PID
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
