package transport

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"unicode/utf8"
)

const MaxBodyBytes = 256 * 1024

var ErrFrameSize = errors.New("bridge frame must contain 1 to 262144 bytes")
var ErrFrameText = errors.New("bridge frame must be NUL-free UTF-8")

type Conn interface {
	ReadContext(context.Context, []byte) (int, error)
	WriteContext(context.Context, []byte) (int, error)
	Close() error
}

func ValidateBody(body []byte) error {
	if len(body) == 0 || len(body) > MaxBodyBytes {
		return ErrFrameSize
	}
	if !utf8.Valid(body) || bytes.IndexByte(body, 0) >= 0 {
		return ErrFrameText
	}
	return nil
}

func ReadFrame(ctx context.Context, conn Conn) ([]byte, error) {
	var header [4]byte
	reader := contextReader{ctx, conn}
	if _, err := io.ReadFull(reader, header[:]); err != nil {
		return nil, err
	}
	sizeBytes := binary.LittleEndian.Uint32(header[:])
	if sizeBytes == 0 || sizeBytes > MaxBodyBytes {
		return nil, ErrFrameSize
	}
	body := make([]byte, sizeBytes)
	if _, err := io.ReadFull(reader, body); err != nil {
		return nil, err
	}
	return body, ValidateBody(body)
}

func WriteFrame(ctx context.Context, conn Conn, body []byte) error {
	if err := ValidateBody(body); err != nil {
		return err
	}
	frame := make([]byte, 4+len(body))
	binary.LittleEndian.PutUint32(frame, uint32(len(body)))
	copy(frame[4:], body)
	for len(frame) > 0 {
		n, err := conn.WriteContext(ctx, frame)
		if err != nil {
			return err
		}
		if n == 0 {
			return io.ErrShortWrite
		}
		frame = frame[n:]
	}
	return nil
}

type contextReader struct {
	ctx  context.Context
	conn Conn
}

func (r contextReader) Read(p []byte) (int, error) { return r.conn.ReadContext(r.ctx, p) }
