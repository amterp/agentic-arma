package client

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/amterp/agentic-arma/internal/bridge/protocol"
	"github.com/amterp/agentic-arma/internal/bridge/transport"
)

type Clock interface {
	Now() time.Time
	WithTimeout(context.Context, time.Duration) (context.Context, context.CancelFunc)
}

type systemClock struct{}

func (systemClock) Now() time.Time { return time.Now() }

func (systemClock) WithTimeout(ctx context.Context, duration time.Duration) (context.Context, context.CancelFunc) {
	return context.WithTimeout(ctx, duration)
}

type Client struct {
	Dial  Dial
	Clock Clock
	NewID func() string
}

func NewLocal() Client {
	return Client{Dial: DialLocal, Clock: systemClock{}, NewID: rand.Text}
}

const MinStatusTimeout = time.Millisecond
const MinExecTimeout = 20 * time.Millisecond

var ErrEncodedScriptSize = errors.New("SQF request exceeds the bridge frame limit after JSON encoding")

type Target struct {
	PID                uint32
	Timeout            time.Duration
	ExpectedGeneration protocol.Generation
	ExpectedMode       protocol.Mode
}

type Status struct {
	PID uint32 `json:"pid"`
	protocol.HelloReply
}

type Indeterminate struct {
	ID  string
	Err error
}

func (e *Indeterminate) Error() string { return e.Err.Error() }
func (e *Indeterminate) Unwrap() error { return e.Err }

func ValidateTimeout(timeout, minimum time.Duration) error {
	maximum := time.Duration(protocol.MaxTimeoutMs) * time.Millisecond
	if timeout < minimum || timeout > maximum {
		return fmt.Errorf("timeout must be between %s and %s", minimum, maximum)
	}
	return nil
}

func (c Client) Status(ctx context.Context, target Target) (Status, error) {
	if err := ValidateTimeout(target.Timeout, MinStatusTimeout); err != nil {
		return Status{}, err
	}
	ctx, cancel := c.Clock.WithTimeout(ctx, target.Timeout)
	defer cancel()
	conn, pid, err := c.Dial(ctx, target.PID)
	if err != nil {
		return Status{}, err
	}
	defer conn.Close()
	hello, err := c.hello(ctx, conn)
	return Status{pid, hello}, err
}

func (c Client) Exec(ctx context.Context, target Target, script string) (protocol.ExecReply, error) {
	if err := ValidateTimeout(target.Timeout, MinExecTimeout); err != nil {
		return protocol.ExecReply{}, err
	}
	deadline := c.Clock.Now().Add(target.Timeout)
	if outer, ok := ctx.Deadline(); ok && outer.Before(deadline) {
		deadline = outer
	}
	ctx, cancel := c.Clock.WithTimeout(ctx, target.Timeout)
	defer cancel()

	conn, _, err := c.Dial(ctx, target.PID)
	if err != nil {
		return protocol.ExecReply{}, err
	}
	defer conn.Close()
	hello, err := c.hello(ctx, conn)
	if err != nil {
		return protocol.ExecReply{}, err
	}
	if target.ExpectedGeneration.Valid() && hello.Generation != target.ExpectedGeneration ||
		target.ExpectedMode != "" && hello.Mode != target.ExpectedMode {
		return protocol.ExecReply{}, errors.New("game or editor state changed before execution")
	}
	if !slices.Contains(hello.Capabilities, protocol.Exec.Command) {
		return protocol.ExecReply{}, errors.New("addon does not advertise exec capability")
	}

	request := protocol.ExecRequest{
		Header: protocol.NewHeader(protocol.Exec, hello.ID), Generation: hello.Generation, Script: script,
		RemainingMs: int(deadline.Sub(c.Clock.Now()).Milliseconds()),
	}
	if request.RemainingMs < 1 {
		return protocol.ExecReply{}, context.DeadlineExceeded
	}
	body, err := json.Marshal(request)
	if err != nil {
		return protocol.ExecReply{}, err
	}
	if err := transport.ValidateBody(body); err != nil {
		if errors.Is(err, transport.ErrFrameSize) {
			return protocol.ExecReply{}, ErrEncodedScriptSize
		}
		return protocol.ExecReply{}, err
	}
	if err := ctx.Err(); err != nil {
		return protocol.ExecReply{}, err
	}

	reply, err := execute(ctx, conn, request.Header, body)
	if err != nil {
		return protocol.ExecReply{}, &Indeterminate{ID: request.ID, Err: err}
	}
	return reply, nil
}

func (c Client) hello(ctx context.Context, conn transport.Conn) (protocol.HelloReply, error) {
	request := protocol.HelloRequest{Header: protocol.NewHeader(protocol.Status, c.NewID())}
	body, err := json.Marshal(request)
	if err != nil {
		return protocol.HelloReply{}, err
	}
	if err := transport.WriteFrame(ctx, conn, body); err != nil {
		return protocol.HelloReply{}, fmt.Errorf("send bridge hello: %w", err)
	}
	payload, err := transport.ReadFrame(ctx, conn)
	if err != nil {
		return protocol.HelloReply{}, fmt.Errorf("read bridge hello: %w", err)
	}
	reply, err := protocol.Decode[protocol.HelloReply](payload)
	if err != nil {
		return protocol.HelloReply{}, fmt.Errorf("decode bridge hello: %w", err)
	}
	if err := reply.Header.Check(request.Header); err != nil {
		return protocol.HelloReply{}, err
	}
	if !reply.Generation.Valid() || !reply.Mode.Supported() || !slices.Contains(reply.Capabilities, protocol.Status.Command) {
		return protocol.HelloReply{}, errors.New("addon is not ready in a supported game state")
	}
	return reply, nil
}

func execute(ctx context.Context, conn transport.Conn, header protocol.Header, body []byte) (protocol.ExecReply, error) {
	if err := transport.WriteFrame(ctx, conn, body); err != nil {
		return protocol.ExecReply{}, fmt.Errorf("send exec request: %w", err)
	}
	payload, err := transport.ReadFrame(ctx, conn)
	if err != nil {
		return protocol.ExecReply{}, fmt.Errorf("read exec reply: %w", err)
	}
	reply, err := protocol.Decode[protocol.ExecReply](payload)
	if err != nil {
		return protocol.ExecReply{}, fmt.Errorf("decode exec reply: %w", err)
	}
	if err := reply.Header.Check(header); err != nil {
		return protocol.ExecReply{}, err
	}
	return reply, reply.Validate()
}
