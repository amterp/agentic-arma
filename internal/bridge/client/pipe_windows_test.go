package client

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/amterp/agentic-arma/internal/bridge/pipeserver"
	"github.com/amterp/agentic-arma/internal/bridge/transport"
	"github.com/amterp/agentic-arma/internal/bridge/winio"
	"golang.org/x/sys/windows"
)

func TestWindowsPipe(t *testing.T) {
	listener, err := pipeserver.Listen()
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	if duplicate, err := pipeserver.Listen(); err == nil {
		duplicate.Close()
		t.Fatal("second server claimed the same pipe")
	}

	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	serverDone := make(chan error, 1)
	payloadRead := make(chan []byte, 1)
	go func() {
		serverDone <- listener.Serve(ctx, func(ctx context.Context, conn transport.Conn) {
			body, err := transport.ReadFrame(ctx, conn)
			if err == nil {
				payloadRead <- body
				_ = transport.WriteFrame(ctx, conn, body)
				_, _ = transport.ReadFrame(ctx, conn)
			}
		})
	}()
	defer func() {
		cancel()
		if err := <-serverDone; err != nil && !errors.Is(err, context.Canceled) {
			t.Errorf("serve: %v", err)
		}
	}()

	sid, err := winio.CurrentUser()
	if err != nil {
		t.Fatal(err)
	}
	wrongSID, err := windows.CreateWellKnownSid(windows.WinLocalSystemSid)
	if err != nil {
		t.Fatal(err)
	}
	pid := windows.GetCurrentProcessId()
	if conn, err := dialPipe(ctx, pid, sid, wrongSID); err == nil {
		conn.Close()
		t.Fatal("verified the wrong pipe owner")
	} else if !strings.Contains(err.Error(), "owner differs") {
		t.Fatalf("wrong-owner open failed before checking the owner: %v", err)
	}

	conn := connectAfterDisconnect(t, ctx, pid)
	defer func() {
		if conn != nil {
			_ = conn.Close()
		}
	}()
	if unexpected, _, err := DialLocal(ctx, pid); !errors.Is(err, ErrBusy) {
		if unexpected != nil {
			unexpected.Close()
		}
		t.Fatalf("second client: got %v, want busy", err)
	}
	body := bytes.Repeat([]byte("日😀"), 20_000)
	if err := transport.WriteFrame(ctx, conn, body); err != nil {
		t.Fatal(err)
	}
	reply, err := transport.ReadFrame(ctx, conn)
	if err != nil || !bytes.Equal(reply, body) {
		t.Fatalf("echo returned %d bytes, %v", len(reply), err)
	}
	if received := <-payloadRead; !bytes.Equal(received, body) {
		t.Fatalf("server read %d bytes, want %d", len(received), len(body))
	}

	waiting, expire := context.WithTimeout(ctx, time.Millisecond)
	defer expire()
	if _, err := transport.ReadFrame(waiting, conn); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("blocked read returned %v, want deadline", err)
	}
	if err := conn.Close(); err != nil {
		t.Fatal(err)
	}
	conn = nil

	reconnected := connectAfterDisconnect(t, ctx, pid)
	reconnected.Close()
	select {
	case <-payloadRead:
		t.Fatal("an unverified connection sent payload data")
	default:
	}
}

func connectAfterDisconnect(t *testing.T, ctx context.Context, pid uint32) transport.Conn {
	t.Helper()
	for {
		conn, _, err := DialLocal(ctx, pid)
		if err == nil {
			return conn
		}
		if !errors.Is(err, ErrBusy) {
			t.Fatalf("open test pipe: %v", err)
		}
		select {
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		case <-time.After(time.Millisecond):
		}
	}
}

func TestWindowsPipeRejectsRedirector(t *testing.T) {
	listener, err := pipeserver.Listen()
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	sid, err := winio.CurrentUser()
	if err != nil {
		t.Fatal(err)
	}
	path := strings.Replace(winio.PipeName(sid, windows.GetCurrentProcessId()), `\\.\`, `\\127.0.0.1\`, 1)
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		t.Fatal(err)
	}
	handle, err := windows.CreateFile(name, windows.FILE_READ_DATA|windows.FILE_WRITE_DATA, 0, nil,
		windows.OPEN_EXISTING, windows.SECURITY_SQOS_PRESENT|windows.SECURITY_IDENTIFICATION, 0)
	if err == nil {
		windows.CloseHandle(handle)
		t.Fatal("pipe accepted a client through the Windows network redirector")
	}
	if !errors.Is(err, windows.ERROR_ACCESS_DENIED) {
		t.Skipf("redirector did not reach the pipe: %v", err)
	}
}
