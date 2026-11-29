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
	PID     uint32
	Timeout time.Duration
	// Pin, when set, is the state the command chose to act on. If the game
	// is in any other when the request would be sent, nothing is sent.
	Pin *Pin
	// Needs are further operations the command will send later; it stops
	// before its first write if the addon lacks one.
	Needs []protocol.Operation
	// Expect, when set, is the editor state the request is written for.
	// The addon checks it just before acting and does nothing if it no
	// longer holds.
	Expect *protocol.Expect
}

type Pin struct {
	PID        uint32
	Generation protocol.Generation
	Mode       protocol.Mode
}

func PinOf(status Status) Pin {
	return Pin{status.PID, status.Generation, status.Mode}
}

var ErrStateChanged = errors.New("the game changed state since the command read it; nothing was sent")

type MissingCapability struct{ Capability string }

func (e *MissingCapability) Error() string {
	return fmt.Sprintf("the addon in the game does not serve %q; it is older than this program. Nothing was sent", e.Capability)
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
	sent, err := c.act(ctx, target, protocol.Exec, func(action protocol.Action) any {
		return protocol.ExecRequest{Action: action, Script: script}
	})
	if errors.Is(err, transport.ErrFrameSize) {
		return protocol.ExecReply{}, ErrEncodedScriptSize
	}
	if err != nil {
		return protocol.ExecReply{}, err
	}
	reply, err := protocol.Decode[protocol.ExecReply](sent.payload)
	if err != nil {
		return protocol.ExecReply{}, &Indeterminate{ID: sent.header.ID, Err: fmt.Errorf("decode exec reply: %w", err)}
	}
	if err := reply.Header.Check(sent.header); err != nil {
		return protocol.ExecReply{}, &Indeterminate{ID: sent.header.ID, Err: err}
	}
	if err := reply.Validate(); err != nil {
		return protocol.ExecReply{}, &Indeterminate{ID: sent.header.ID, Err: err}
	}
	return reply, nil
}

// Done is the answer to a typed operation and the hello it was sent under.
type Done[Reply any] struct {
	Reply  Reply
	Result protocol.Result
	Status Status
}

// Do sends one typed operation. An error that is not *Indeterminate means
// nothing was sent.
func Do[Request, Reply any](ctx context.Context, c Client, target Target, op protocol.Operation, build func(protocol.Action) Request) (Done[Reply], error) {
	sent, err := c.act(ctx, target, op, func(action protocol.Action) any { return build(action) })
	if err != nil {
		return Done[Reply]{}, err
	}
	unsure := func(err error) error {
		if op.Read {
			return err
		}
		return &Indeterminate{ID: sent.header.ID, Err: err}
	}
	reply, result, err := protocol.DecodeReply[Reply](sent.payload)
	if err != nil {
		return Done[Reply]{}, unsure(fmt.Errorf("decode %s reply: %w", op.Name, err))
	}
	if err := result.Header.Check(sent.header); err != nil {
		return Done[Reply]{}, unsure(err)
	}
	return Done[Reply]{reply, result, sent.status}, nil
}

type sent struct {
	payload []byte
	header  protocol.Header
	status  Status
}

// act dials, says hello, checks that the addon serves what the command
// needs and that the game is still in the state the command chose, and only
// then sends the request.
func (c Client) act(ctx context.Context, target Target, op protocol.Operation, build func(protocol.Action) any) (sent, error) {
	if err := ValidateTimeout(target.Timeout, MinExecTimeout); err != nil {
		return sent{}, err
	}
	deadline := c.Clock.Now().Add(target.Timeout)
	if outer, ok := ctx.Deadline(); ok && outer.Before(deadline) {
		deadline = outer
	}
	ctx, cancel := c.Clock.WithTimeout(ctx, target.Timeout)
	defer cancel()

	conn, pid, err := c.Dial(ctx, target.PID)
	if err != nil {
		return sent{}, err
	}
	defer conn.Close()
	hello, err := c.hello(ctx, conn)
	if err != nil {
		return sent{}, err
	}
	for _, needed := range append([]protocol.Operation{op}, target.Needs...) {
		if !slices.Contains(hello.Capabilities, needed.Capability) {
			return sent{}, &MissingCapability{needed.Capability}
		}
	}
	if target.Expect != nil && !slices.Contains(hello.Capabilities, protocol.EdenState.Capability) {
		// An older addon would ignore the expected state and act anyway.
		return sent{}, &MissingCapability{protocol.EdenState.Capability}
	}
	status := Status{pid, hello}
	if target.Pin != nil && *target.Pin != PinOf(status) {
		return sent{}, ErrStateChanged
	}

	action := protocol.Action{Header: protocol.NewHeader(op, hello.ID), Generation: hello.Generation,
		RemainingMs: int(deadline.Sub(c.Clock.Now()).Milliseconds())}
	if target.Expect != nil {
		action.Expect = *target.Expect
	}
	if action.RemainingMs < 1 {
		return sent{}, context.DeadlineExceeded
	}
	body, err := json.Marshal(build(action))
	if err != nil {
		return sent{}, err
	}
	if err := transport.ValidateBody(body); err != nil {
		return sent{}, err
	}
	if err := ctx.Err(); err != nil {
		return sent{}, err
	}

	unsure := func(err error) error {
		if op.Read {
			return err
		}
		return &Indeterminate{ID: action.ID, Err: err}
	}
	if err := transport.WriteFrame(ctx, conn, body); err != nil {
		return sent{}, unsure(fmt.Errorf("send %s request: %w", op.Name, err))
	}
	payload, err := transport.ReadFrame(ctx, conn)
	if err != nil {
		return sent{}, unsure(fmt.Errorf("read %s reply: %w", op.Name, err))
	}
	return sent{payload, action.Header, status}, nil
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
	if !reply.Generation.Valid() || !reply.Mode.Supported() || !slices.Contains(reply.Capabilities, protocol.Status.Capability) {
		return protocol.HelloReply{}, errors.New("addon is not ready in a supported game state")
	}
	return reply, nil
}
