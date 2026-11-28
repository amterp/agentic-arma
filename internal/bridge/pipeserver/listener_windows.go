package pipeserver

import (
	"context"
	"errors"
	"fmt"
	"unsafe"

	"github.com/amterp/agentic-arma/internal/bridge/transport"
	"github.com/amterp/agentic-arma/internal/bridge/winio"
	"golang.org/x/sys/windows"
)

const bufferBytes = 64 * 1024

type Listener struct {
	handle windows.Handle
}

func Listen() (*Listener, error) {
	sid, err := winio.CurrentUser()
	if err != nil {
		return nil, err
	}
	name := winio.PipeName(sid, windows.GetCurrentProcessId())
	descriptor, err := windows.SecurityDescriptorFromString(fmt.Sprintf("O:%sD:P(A;;GA;;;%s)", sid, sid))
	if err != nil {
		return nil, err
	}
	attrs := windows.SecurityAttributes{SecurityDescriptor: descriptor}
	attrs.Length = uint32(unsafe.Sizeof(attrs))
	path, err := windows.UTF16PtrFromString(name)
	if err != nil {
		return nil, err
	}
	handle, err := windows.CreateNamedPipe(path,
		windows.PIPE_ACCESS_DUPLEX|windows.FILE_FLAG_FIRST_PIPE_INSTANCE|windows.FILE_FLAG_OVERLAPPED,
		windows.PIPE_TYPE_BYTE|windows.PIPE_READMODE_BYTE|windows.PIPE_WAIT|windows.PIPE_REJECT_REMOTE_CLIENTS,
		1, bufferBytes, bufferBytes, 0, &attrs)
	if err != nil {
		return nil, fmt.Errorf("create bridge pipe: %w", err)
	}
	return &Listener{handle}, nil
}

func (l *Listener) Close() error { return windows.CloseHandle(l.handle) }

func (l *Listener) Serve(ctx context.Context, handleConn func(context.Context, transport.Conn)) error {
	for ctx.Err() == nil {
		_, err := winio.Overlapped(ctx, l.handle, func(op *windows.Overlapped, _ *uint32) error {
			return windows.ConnectNamedPipe(l.handle, op)
		})
		switch {
		case err == nil || errors.Is(err, windows.ERROR_PIPE_CONNECTED):
			handleConn(ctx, winio.Stream{Handle: l.handle})
		case !errors.Is(err, windows.ERROR_NO_DATA):
			return err
		}
		if err := windows.DisconnectNamedPipe(l.handle); err != nil && !errors.Is(err, windows.ERROR_PIPE_NOT_CONNECTED) {
			return err
		}
	}
	return ctx.Err()
}
