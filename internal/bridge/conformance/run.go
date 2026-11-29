package conformance

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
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
	// Await waits until the game is in a mode, and for a preview until its
	// mission clock runs, by reading only. It fails if that never comes.
	Await(ctx context.Context, mode protocol.Mode) error
	// Admit is asked, with the hello the case's request will be bound to,
	// whether the case may send its request to this game state.
	Admit(hello protocol.HelloReply, c WireCase) error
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
	remembered := map[string]float64{}
	if err := runWireStep(ctx, subject, c, remembered); err != nil {
		return err
	}
	for i, step := range c.Then {
		if err := runWireStep(ctx, subject, step, remembered); err != nil {
			return fmt.Errorf("follow-up %d: %w", i+1, err)
		}
	}
	return nil
}

func runWireStep(ctx context.Context, subject Subject, c WireCase, remembered map[string]float64) error {
	mode := c.Mode
	if mode == "" {
		mode = protocol.Eden
	}
	if c.Await != "" {
		mode = c.Await
		if err := subject.Advance(ctx, time.Duration(c.WaitMs)*time.Millisecond); err != nil {
			return err
		}
		if err := subject.Await(ctx, mode); err != nil {
			return err
		}
	} else if err := subject.Enter(ctx, mode); err != nil {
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

	id := helloID
	if c.ID != "" {
		id = c.ID
	}
	header := protocol.NewHeader(protocol.Status, id)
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
	if err := subject.Admit(hello, c); err != nil {
		return err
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

	op, err := c.operation()
	if err != nil {
		return err
	}
	script := c.ScriptText()
	body := []byte(c.Body)
	if len(body) == 0 {
		action := protocol.Action{Header: protocol.NewHeader(op, header.ID), Generation: hello.Generation, RemainingMs: budgetMs}
		var request any = protocol.ExecRequest{Action: action, Script: script}
		if c.Operation != "" {
			request = action
		}
		if body, err = json.Marshal(request); err != nil {
			return err
		}
		if len(c.Override) > 0 || len(c.Fields) > 0 || len(c.FieldsRemembered) > 0 || len(c.FieldsRememberedLists) > 0 {
			var message map[string]any
			if err := json.Unmarshal(body, &message); err != nil {
				return err
			}
			for field, name := range c.FieldsRemembered {
				message[field] = remembered[name]
			}
			for field, names := range c.FieldsRememberedLists {
				values := make([]float64, len(names))
				for i, name := range names {
					values[i] = remembered[name]
				}
				message[field] = values
			}
			for _, fields := range []map[string]any{c.Fields, c.Override} {
				for key, value := range fields {
					message[key] = value
				}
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
	if c.WantOutcome == "closed" {
		if err == nil {
			return fmt.Errorf("wanted the connection closed, got %s", clip(reply))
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
	if c.Operation != "" {
		return checkTyped(c, op, body, reply, remembered)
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

// checkTyped checks the reply to a typed operation. The reply is decoded as
// the client decodes it first, so a field the addon left out or added fails
// the case whether or not the case names it.
func checkTyped(c WireCase, op protocol.Operation, body, reply []byte, remembered map[string]float64) error {
	decoded := reflect.New(op.Reply).Interface()
	result, err := protocol.DecodeReplyInto(reply, decoded)
	if err != nil {
		return fmt.Errorf("%w: %s", err, clip(reply))
	}
	var sent protocol.Header
	if err := json.Unmarshal(body, &sent); err != nil {
		return err
	}
	sent.Version = protocol.Version
	if err := result.Header.Check(sent); err != nil {
		return fmt.Errorf("%w: %s", err, clip(reply))
	}
	if result.Outcome != c.WantOutcome || result.Message != c.WantMessage {
		return fmt.Errorf("got outcome %q and message %q, want %q and %q", result.Outcome, result.Message, c.WantOutcome, c.WantMessage)
	}
	var fields map[string]any
	if err := json.Unmarshal(reply, &fields); err != nil {
		return err
	}
	for name, want := range c.WantFields {
		if got, present := fieldAt(fields, name); !present || !reflect.DeepEqual(got, want) {
			gotText, _ := json.Marshal(got)
			wantText, _ := json.Marshal(want)
			return fmt.Errorf("reply field %q is %s, want %s", name, gotText, wantText)
		}
	}
	if len(c.WantDiffer) == 2 {
		first, okA := fieldAt(fields, c.WantDiffer[0])
		second, okB := fieldAt(fields, c.WantDiffer[1])
		if !okA || !okB || reflect.DeepEqual(first, second) {
			return fmt.Errorf("reply fields %q and %q do not differ: %s", c.WantDiffer[0], c.WantDiffer[1], clip(reply))
		}
	}
	if len(c.WantGreater) == 2 {
		first, _ := fieldAt(fields, c.WantGreater[0])
		second, _ := fieldAt(fields, c.WantGreater[1])
		greater, okA := first.(float64)
		lesser, okB := second.(float64)
		if !okA || !okB || greater <= lesser {
			return fmt.Errorf("reply field %q is not greater than %q: %s", c.WantGreater[0], c.WantGreater[1], clip(reply))
		}
	}
	if delta := c.WantDelta; delta != nil {
		from := delta.Before
		before, _ := fieldAt(fields, delta.Before)
		first, beforeOK := before.(float64)
		if delta.BeforeRemembered != "" {
			from = "the remembered " + delta.BeforeRemembered
			first, beforeOK = remembered[delta.BeforeRemembered]
		}
		after, _ := fieldAt(fields, delta.After)
		second, afterOK := after.(float64)
		if !beforeOK || !afterOK || second-first != float64(delta.By) {
			return fmt.Errorf("reply field %q does not differ by %d from %s (%v): %s",
				delta.After, delta.By, from, first, clip(reply))
		}
	}
	for name, path := range c.Remember {
		value, _ := fieldAt(fields, path)
		number, ok := value.(float64)
		// An Eden ID travels as a decimal string.
		if text, isText := value.(string); isText {
			parsed, err := strconv.ParseFloat(text, 64)
			number, ok = parsed, err == nil
		}
		if !ok {
			return fmt.Errorf("reply field %q, to remember as %q, is not a number: %s", path, name, clip(reply))
		}
		remembered[name] = number
	}
	return nil
}

func fieldAt(fields map[string]any, path string) (any, bool) {
	var current any = fields
	for _, part := range strings.Split(path, ".") {
		switch value := current.(type) {
		case map[string]any:
			next, ok := value[part]
			if !ok {
				return nil, false
			}
			current = next
		case []any:
			index, err := strconv.Atoi(part)
			if err != nil || index < 0 || index >= len(value) {
				return nil, false
			}
			current = value[index]
		default:
			return nil, false
		}
	}
	return current, true
}
