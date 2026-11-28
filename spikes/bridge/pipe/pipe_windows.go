//go:build windows

// Package pipe opens the spike's named pipe. The extension and the control
// server for the remote-client test share it so both use one descriptor.
package pipe

import (
	"errors"
	"fmt"
	"unsafe"

	"golang.org/x/sys/windows"
)

const bufferSize = 64 * 1024

type Listener struct {
	handle windows.Handle
	// SDDL is the security descriptor the pipe was created with.
	SDDL string
}

// Listen creates a single-instance byte pipe that only the process's own
// user may open. rejectRemote adds PIPE_REJECT_REMOTE_CLIENTS.
func Listen(name string, rejectRemote bool) (*Listener, error) {
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return nil, fmt.Errorf("read the process user: %w", err)
	}
	sid := user.User.Sid.String()
	// Protected DACL, one allow entry: nothing is inherited from the pipe
	// filesystem's default, which would grant read access to Everyone.
	sddl := fmt.Sprintf("O:%sD:P(A;;GA;;;%s)", sid, sid)
	descriptor, err := windows.SecurityDescriptorFromString(sddl)
	if err != nil {
		return nil, fmt.Errorf("build the security descriptor: %w", err)
	}
	attributes := windows.SecurityAttributes{SecurityDescriptor: descriptor}
	attributes.Length = uint32(unsafe.Sizeof(attributes))

	namePtr, err := windows.UTF16PtrFromString(name)
	if err != nil {
		return nil, err
	}
	mode := uint32(windows.PIPE_TYPE_BYTE | windows.PIPE_READMODE_BYTE | windows.PIPE_WAIT)
	if rejectRemote {
		mode |= windows.PIPE_REJECT_REMOTE_CLIENTS
	}
	handle, err := windows.CreateNamedPipe(
		namePtr,
		windows.PIPE_ACCESS_DUPLEX|windows.FILE_FLAG_FIRST_PIPE_INSTANCE,
		mode,
		1,
		bufferSize,
		bufferSize,
		0,
		&attributes,
	)
	if err != nil {
		return nil, fmt.Errorf("create pipe %s: %w", name, err)
	}
	return &Listener{handle: handle, SDDL: sddl}, nil
}

// Accept blocks until a client connects.
func (l *Listener) Accept() error {
	err := windows.ConnectNamedPipe(l.handle, nil)
	if err == nil || errors.Is(err, windows.ERROR_PIPE_CONNECTED) {
		return nil
	}
	return err
}

func (l *Listener) Disconnect() {
	_ = windows.DisconnectNamedPipe(l.handle)
}

// Read and Write must not run concurrently: the handle is synchronous, so a
// blocked read would hold up a write on another thread.
func (l *Listener) Read(p []byte) (int, error) {
	var n uint32
	err := windows.ReadFile(l.handle, p, &n, nil)
	return int(n), err
}

func (l *Listener) Write(p []byte) (int, error) {
	var n uint32
	err := windows.WriteFile(l.handle, p, &n, nil)
	return int(n), err
}
