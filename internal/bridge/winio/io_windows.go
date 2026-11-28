package winio

import (
	"context"
	"errors"
	"io"
	"runtime"

	"golang.org/x/sys/windows"
)

type Stream struct {
	Handle windows.Handle
	Owned  bool
}

func (s Stream) ReadContext(ctx context.Context, p []byte) (int, error) {
	n, err := Overlapped(ctx, s.Handle, func(op *windows.Overlapped, n *uint32) error {
		return windows.ReadFile(s.Handle, p, n, op)
	})
	runtime.KeepAlive(p)
	if errors.Is(err, windows.ERROR_BROKEN_PIPE) || errors.Is(err, windows.ERROR_NO_DATA) {
		return int(n), io.EOF
	}
	return int(n), err
}

func (s Stream) WriteContext(ctx context.Context, p []byte) (int, error) {
	n, err := Overlapped(ctx, s.Handle, func(op *windows.Overlapped, n *uint32) error {
		return windows.WriteFile(s.Handle, p, n, op)
	})
	runtime.KeepAlive(p)
	return int(n), err
}

func (s Stream) Close() error {
	if s.Owned {
		return windows.CloseHandle(s.Handle)
	}
	return nil
}

func Overlapped(ctx context.Context, handle windows.Handle, start func(*windows.Overlapped, *uint32) error) (uint32, error) {
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	event, err := windows.CreateEvent(nil, 1, 0, nil)
	if err != nil {
		return 0, err
	}
	defer windows.CloseHandle(event)

	op := &windows.Overlapped{HEvent: event}
	var n uint32
	if err := start(op, &n); !errors.Is(err, windows.ERROR_IO_PENDING) {
		return n, err
	}
	cancelled := make(chan struct{})
	stop := context.AfterFunc(ctx, func() {
		_ = windows.CancelIoEx(handle, op)
		close(cancelled)
	})
	err = windows.GetOverlappedResult(handle, op, &n, true)
	// The cancellation callback may still be using op even when I/O finished.
	if !stop() {
		<-cancelled
	}
	if errors.Is(err, windows.ERROR_OPERATION_ABORTED) && ctx.Err() != nil {
		return n, ctx.Err()
	}
	return n, err
}
