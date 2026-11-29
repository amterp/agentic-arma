package conformance_test

import (
	"context"
	"errors"
	"fmt"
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
	script := c.ScriptText()
	game.Evaluate = func(got string) bridgetest.Result {
		if got != script || (c.WantOutcome != protocol.Completed && c.WantOutcome != protocol.Aborted) {
			t.Fatalf("unexpected execution of %d script bytes", len(got))
		}
		return bridgetest.EngineAnswer(got)
	}
	if err := conformance.RunWire(t.Context(), fakeSubject{t, game}, c); err != nil {
		t.Fatal(err)
	}
}

// fakeSubject runs a case against the fake game, advancing its frames and
// clock by hand inside a synctest bubble.
type fakeSubject struct {
	t    *testing.T
	game *bridgetest.Game
}

func (s fakeSubject) Enter(_ context.Context, mode protocol.Mode) error {
	if mode == protocol.Debrief {
		// A debriefing follows a preview, as it does in the game.
		s.game.Enter(protocol.Preview)
	}
	s.game.Enter(mode)
	return nil
}

func (s fakeSubject) Await(_ context.Context, mode protocol.Mode) error {
	// The game moves between modes on a frame.
	s.game.Frame()
	if got, _ := s.game.State(); got != mode {
		return fmt.Errorf("the game is in %q and never reached %q", got, mode)
	}
	return nil
}

func (s fakeSubject) Admit(protocol.HelloReply, conformance.WireCase) error { return nil }

func (s fakeSubject) Dial(context.Context) (transport.Conn, error) {
	// The server frees the pipe only after it has seen the last client leave.
	synctest.Wait()
	return dial(s.t, s.game), nil
}

func (s fakeSubject) Advance(_ context.Context, elapsed time.Duration) error {
	s.game.Clock.Advance(elapsed)
	return nil
}

func (s fakeSubject) Exchange(_ context.Context, conn transport.Conn, body []byte, expectSilence bool) ([]byte, error) {
	reply, err := exchange(s.t, s.game, conn, body, expectSilence)
	if expectSilence && errors.Is(err, context.Canceled) {
		return nil, conformance.ErrNoReply
	}
	return reply, err
}

func dial(t *testing.T, game *bridgetest.Game) transport.Conn {
	t.Helper()
	conn, _, err := game.Dial(t.Context(), 0)
	if err != nil {
		t.Fatal(err)
	}
	return conn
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
