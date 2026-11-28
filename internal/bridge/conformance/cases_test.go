package conformance_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"testing"
	"testing/synctest"
	"time"
	"unicode/utf8"

	"github.com/amterp/agentic-arma/internal/bridge/bridgetest"
	"github.com/amterp/agentic-arma/internal/bridge/conformance"
	"github.com/amterp/agentic-arma/internal/bridge/protocol"
	"github.com/amterp/agentic-arma/internal/bridge/transport"
)

func TestConformance(t *testing.T) {
	cases, err := conformance.Cases()
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range cases {
		t.Run(c.Name, func(t *testing.T) {
			if c.Probe != nil {
				t.Skipf("engine probe on Arma %s", c.Probe.GameVersion)
			}
			synctest.Test(t, func(t *testing.T) {
				game := bridgetest.NewGame()
				if c.Engine != nil {
					runEngineCase(t, game, *c.Engine)
				} else {
					runWireCase(t, game, *c.Wire)
				}
			})
		})
	}
}

func runEngineCase(t *testing.T, game *bridgetest.Game, c conformance.EngineCase) {
	t.Helper()
	switch c.Action {
	case "fill_and_drain", "stop_frames_then_drain", "lose_on_entry":
		for i := range c.Count {
			if got, want := game.QueueCallback(), c.FirstReturn-i; got != want {
				t.Fatalf("callback %d returned %d, want %d", i, got, want)
			}
		}
		if last := c.FirstReturn - c.Count + 1; last != c.LastReturn {
			t.Fatalf("last callback slot count %d, want %d", last, c.LastReturn)
		}
		if c.Overflow < 0 && game.QueueCallback() != c.Overflow {
			t.Fatal("full callback queue accepted another callback")
		}
		if c.Action == "stop_frames_then_drain" {
			game.FramesStopped = true
			game.Frame()
			if game.DeliveredCallbacks() != 0 || game.QueueCallback() != c.Overflow {
				t.Fatal("the game drained callbacks without a frame")
			}
			game.FramesStopped = false
		}
		if c.Action == "lose_on_entry" {
			game.Enter(protocol.Mode("loading"))
			game.Frame()
			game.Enter(protocol.Preview)
		}
		game.Frame()
		if got := game.DeliveredCallbacks(); got != c.Delivered {
			t.Fatalf("delivered %d callbacks, want %d", got, c.Delivered)
		}
	case "chunk_buffer":
		conn := dial(t, game)
		defer conn.Close()
		body := strings.Repeat("日😀:", c.OutputBytes/3)
		write := make(chan error, 1)
		go func() { write <- transport.WriteFrame(t.Context(), conn, []byte(body)) }()
		synctest.Wait()
		if err := <-write; err != nil {
			t.Fatal(err)
		}
		var rebuilt strings.Builder
		for {
			chunk, ok := game.Extension.Call("poll", nil, c.OutputBytes)
			if !ok {
				t.Fatal("poll was rejected")
			}
			if chunk == "" {
				break
			}
			if len(chunk) >= c.OutputBytes || !utf8.ValidString(chunk) {
				t.Fatalf("invalid chunk of %d bytes", len(chunk))
			}
			parts := strings.SplitN(chunk, ":", 4)
			rebuilt.WriteString(parts[3])
		}
		if rebuilt.String() != body {
			t.Fatalf("got %d bytes after polling, want %d", rebuilt.Len(), len(body))
		}
	case "argument_quoting":
		out, ok := transport.UnquoteArgument(`"a ""日😀"" b"`)
		if !ok || out != `a "日😀" b` {
			t.Fatalf("unquoted argument was %q, accepted %t", out, ok)
		}
	default:
		t.Fatalf("unknown engine probe %q", c.Action)
	}
}

func runWireCase(t *testing.T, game *bridgetest.Game, c conformance.WireCase) {
	t.Helper()
	if c.Mode != "" {
		game.Enter(c.Mode)
	}
	script := c.Script
	if script == "" {
		script = "nil"
	}
	if c.LiteralCopies > 0 {
		script = strconv.Quote(strings.Repeat(script, c.LiteralCopies))
	}
	game.Evaluate = func(got string) bridgetest.Result {
		if got != script || (c.WantOutcome != protocol.Completed && c.WantOutcome != protocol.Aborted) {
			t.Fatalf("unexpected execution of %d script bytes", len(got))
		}
		switch got {
		case "nil", "_undefinedThing + 1":
			return bridgetest.Result{Type: "nil"}
		case `1 + "a"`:
			return bridgetest.Result{Aborted: true, Errors: []protocol.ScriptError{
				{Message: "Generic error in expression", File: "", Line: "1", PositionBytes: "2"},
			}}
		case `_response = 19; _ticket = "client"; _response`:
			value := "19"
			return bridgetest.Result{Type: "SCALAR", Value: &value}
		case "1234567":
			return bridgetest.Result{Type: "SCALAR", Value: &got}
		default:
			return bridgetest.Result{Type: "STRING", Value: &got}
		}
	}
	conn := dial(t, game)
	defer func() { _ = conn.Close() }()
	header := protocol.NewHeader(protocol.Status, "case-id")
	helloBody := encode(t, protocol.HelloRequest{Header: header})
	helloData, err := exchange(t, game, conn, helloBody, false)
	if err != nil {
		t.Fatal(err)
	}
	hello, err := protocol.Decode[protocol.HelloReply](helloData)
	if err != nil || hello.Header.Check(header) != nil || !hello.Generation.Valid() {
		t.Fatalf("invalid hello reply %s: %v", helloData, err)
	}
	if c.SecondConnection {
		_ = conn.Close()
		synctest.Wait()
		conn = dial(t, game)
	}
	if c.Enter != "" {
		game.Enter(c.Enter)
	}
	body := []byte(c.Body)
	if len(body) == 0 {
		request := protocol.ExecRequest{Header: protocol.NewHeader(protocol.Exec, header.ID),
			Generation: hello.Generation, RemainingMs: 1000, Script: script}
		body = encode(t, request)
		if len(c.Override) > 0 {
			var message map[string]any
			if err := json.Unmarshal(body, &message); err != nil {
				t.Fatal(err)
			}
			for key, value := range c.Override {
				message[key] = value
			}
			body = encode(t, message)
		}
	}
	game.Clock.Advance(time.Duration(c.AdvanceMs) * time.Millisecond)
	reply, err := exchange(t, game, conn, body, c.WantOutcome == "no_reply")
	if c.WantOutcome == "no_reply" {
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("wanted no reply before cancellation, got %s, %v", reply, err)
		}
		return
	}
	if err != nil {
		t.Fatal(err)
	}
	if c.WantOutcome == "empty_reply" {
		if !bytes.Equal(reply, []byte("{}")) {
			t.Fatalf("got %s, want empty JSON object", reply)
		}
		return
	}
	result, err := protocol.Decode[protocol.ExecReply](reply)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Errors) != c.WantErrors {
		t.Fatalf("got %d errors, want %d", len(result.Errors), c.WantErrors)
	}
	if result.Outcome != c.WantOutcome || result.Message != c.WantMessage {
		t.Fatalf("got outcome %q, message %q", result.Outcome, result.Message)
	}
	if c.LiteralCopies > 0 {
		c.WantValue = &script
	}
	if c.WantValue == nil && result.Value != nil || c.WantValue != nil &&
		(result.Value == nil || *result.Value != *c.WantValue) {
		t.Fatal("reply did not preserve the expected SQF value")
	}
}

func dial(t *testing.T, game *bridgetest.Game) transport.Conn {
	t.Helper()
	conn, _, err := game.Dial(t.Context(), 0)
	if err != nil {
		t.Fatal(err)
	}
	return conn
}

func encode(t *testing.T, value any) []byte {
	t.Helper()
	body, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return body
}

func exchange(t *testing.T, game *bridgetest.Game, conn transport.Conn, body []byte, cancelBeforeReply bool) ([]byte, error) {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	type result struct {
		payload []byte
		err     error
	}
	done := make(chan result, 1)
	go func() {
		if err := transport.WriteFrame(ctx, conn, body); err != nil {
			done <- result{nil, err}
			return
		}
		reply, err := transport.ReadFrame(ctx, conn)
		done <- result{reply, err}
	}()
	synctest.Wait()
	for range 8 {
		game.Frame()
		synctest.Wait()
	}
	if cancelBeforeReply {
		cancel()
		synctest.Wait()
	}
	select {
	case r := <-done:
		return r.payload, r.err
	default:
		t.Fatal("wire request did not complete")
		return nil, nil
	}
}
