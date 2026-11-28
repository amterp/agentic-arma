package conformance

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/amterp/agentic-arma/internal/bridge/protocol"
	"github.com/amterp/agentic-arma/internal/bridge/transport"
)

// Subject is the bridge a wire case runs against: the fake game in the
// component tests, the real game in the game suite. RunWire is the one
// definition of what a case means, so the two cannot drift apart.
type Subject interface {
	// Enter brings the game to a mode. With a connection open it happens
	// between the hello and the request. A subject that cannot get there
	// returns an error wrapping ErrCannotEnter.
	Enter(ctx context.Context, mode protocol.Mode) error
	Dial(ctx context.Context) (transport.Conn, error)
	// Exchange sends one frame and returns the reply. When the case
	// expects silence, it returns ErrNoReply once it has waited long
	// enough to be sure no reply is coming.
	Exchange(ctx context.Context, conn transport.Conn, body []byte, expectSilence bool) ([]byte, error)
	Advance(ctx context.Context, elapsed time.Duration) error
}

var ErrCannotEnter = errors.New("the subject cannot be brought to this state")
var ErrNoReply = errors.New("no reply")

const helloID = "case-id"
const budgetMs = 1000

// ScriptText is the SQF a case sends.
func (c WireCase) ScriptText() string {
	script := c.Script
	if script == "" {
		script = "nil"
	}
	if c.LiteralCopies > 0 {
		script = strconv.Quote(strings.Repeat(script, c.LiteralCopies))
	}
	return script
}

// RunWire runs one case and returns nil when the subject behaved as the
// case says. An error wrapping ErrCannotEnter means the case did not run.
func RunWire(ctx context.Context, subject Subject, c WireCase) error {
	mode := c.Mode
	if mode == "" {
		mode = protocol.Eden
	}
	if err := subject.Enter(ctx, mode); err != nil {
		return err
	}
	conn, err := subject.Dial(ctx)
	if err != nil {
		return fmt.Errorf("connect: %w", err)
	}
	// conn changes when the case reconnects, and a failed reconnect leaves none.
	defer func() {
		if conn != nil {
			_ = conn.Close()
		}
	}()

	header := protocol.NewHeader(protocol.Status, helloID)
	helloBody, err := json.Marshal(protocol.HelloRequest{Header: header})
	if err != nil {
		return err
	}
	helloData, err := subject.Exchange(ctx, conn, helloBody, false)
	if err != nil {
		return fmt.Errorf("hello: %w", err)
	}
	hello, err := protocol.Decode[protocol.HelloReply](helloData)
	if err != nil || hello.Header.Check(header) != nil || !hello.Generation.Valid() {
		return fmt.Errorf("invalid hello reply %s: %v", helloData, err)
	}
	if hello.Mode != mode {
		return fmt.Errorf("the game is in mode %q, and the case needs %q", hello.Mode, mode)
	}
	if c.SecondConnection {
		_ = conn.Close()
		if conn, err = subject.Dial(ctx); err != nil {
			conn = nil
			return fmt.Errorf("second connection: %w", err)
		}
	}
	if c.Enter != "" {
		if err := subject.Enter(ctx, c.Enter); err != nil {
			return err
		}
	}

	script := c.ScriptText()
	body := []byte(c.Body)
	if len(body) == 0 {
		request := protocol.ExecRequest{Header: protocol.NewHeader(protocol.Exec, header.ID),
			Generation: hello.Generation, RemainingMs: budgetMs, Script: script}
		if body, err = json.Marshal(request); err != nil {
			return err
		}
		if len(c.Override) > 0 {
			var message map[string]any
			if err := json.Unmarshal(body, &message); err != nil {
				return err
			}
			for key, value := range c.Override {
				message[key] = value
			}
			if body, err = json.Marshal(message); err != nil {
				return err
			}
		}
	}
	if err := subject.Advance(ctx, time.Duration(c.AdvanceMs)*time.Millisecond); err != nil {
		return err
	}

	silence := c.WantOutcome == "no_reply"
	reply, err := subject.Exchange(ctx, conn, body, silence)
	if silence {
		if !errors.Is(err, ErrNoReply) {
			return fmt.Errorf("wanted no reply, got %s, %v", clip(reply), err)
		}
		return nil
	}
	if err != nil {
		return fmt.Errorf("request: %w", err)
	}
	if c.WantOutcome == "empty_reply" {
		if !bytes.Equal(reply, []byte("{}")) {
			return fmt.Errorf("got %s, want an empty JSON object", clip(reply))
		}
		return nil
	}
	result, err := protocol.Decode[protocol.ExecReply](reply)
	if err != nil {
		return fmt.Errorf("decode reply %s: %w", clip(reply), err)
	}
	// A reply the client would refuse is not a pass, whatever it carries.
	var sent protocol.Header
	if err := json.Unmarshal(body, &sent); err != nil {
		return fmt.Errorf("the case sent a body with no header and expects a full reply: %w", err)
	}
	sent.Version = protocol.Version
	if err := result.Header.Check(sent); err != nil {
		return fmt.Errorf("%w: %s", err, clip(reply))
	}
	if err := result.Validate(); err != nil {
		return fmt.Errorf("%w: %s", err, clip(reply))
	}
	if len(result.Errors) != c.WantErrors {
		return fmt.Errorf("got %d script errors, want %d: %s", len(result.Errors), c.WantErrors, clip(reply))
	}
	if result.Outcome != c.WantOutcome || result.Message != c.WantMessage {
		return fmt.Errorf("got outcome %q and message %q, want %q and %q", result.Outcome, result.Message, c.WantOutcome, c.WantMessage)
	}
	for _, scriptError := range result.Errors {
		if c.WantPositionBytes != "" && scriptError.PositionBytes != c.WantPositionBytes {
			return fmt.Errorf("a script error is at byte %s, want %s", scriptError.PositionBytes, c.WantPositionBytes)
		}
		if c.WantErrorMessage != "" && scriptError.Message != c.WantErrorMessage {
			return fmt.Errorf("a script error says %q, want %q", scriptError.Message, c.WantErrorMessage)
		}
	}
	want := c.WantValue
	if c.LiteralCopies > 0 {
		want = &script
	}
	if (want == nil) != (result.Value == nil) || (want != nil && *result.Value != *want) {
		return fmt.Errorf("the reply's value differs from the expected SQF value: got %s", clip(reply))
	}
	return nil
}

func clip(text []byte) string {
	const limit = 300
	if len(text) > limit {
		return string(text[:limit]) + fmt.Sprintf("... (%d bytes)", len(text))
	}
	return string(text)
}
