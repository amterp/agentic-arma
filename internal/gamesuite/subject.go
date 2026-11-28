package gamesuite

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/amterp/agentic-arma/internal/bridge/client"
	"github.com/amterp/agentic-arma/internal/bridge/conformance"
	"github.com/amterp/agentic-arma/internal/bridge/protocol"
	"github.com/amterp/agentic-arma/internal/bridge/transport"
)

const (
	requestLimit    = 10 * time.Second
	silenceLimit    = 3 * time.Second
	transitionLimit = 60 * time.Second
	pollInterval    = 250 * time.Millisecond
)

// gameSubject runs cases over the real pipe and moves the game between the
// editor, a preview and the debriefing with the same exec an agent would use.
type gameSubject struct {
	Options
	holdsConnection bool
}

func (s *gameSubject) target() client.Target {
	return client.Target{PID: s.PID, Timeout: requestLimit}
}

func (s *gameSubject) exec(ctx context.Context, script string) (string, error) {
	reply, err := s.Bridge.Exec(ctx, s.target(), script)
	if err != nil {
		return "", err
	}
	if reply.Outcome != protocol.Completed || len(reply.Errors) > 0 {
		return "", fmt.Errorf("%q ended as %q with %d script errors: %s", script, reply.Outcome, len(reply.Errors), reply.Message)
	}
	if reply.Value == nil {
		return "", nil
	}
	return *reply.Value, nil
}

func (s *gameSubject) Enter(ctx context.Context, mode protocol.Mode) error {
	switch mode {
	case protocol.Eden, protocol.Preview, protocol.Debrief:
	case protocol.SinglePlay:
		return cannotEnter(mode, "a mission outside the editor is started from the main menu, where the bridge does not serve")
	default:
		return cannotEnter(mode, "the suite has no way to bring the game to this state")
	}
	if s.holdsConnection {
		return cannotEnter(mode, "the bridge serves one connection at a time, so nothing can change the game's state while a case holds the connection")
	}
	// At most a full lap: editor, preview, debriefing, editor.
	for range 4 {
		status, err := s.Bridge.Status(ctx, s.target())
		if err != nil {
			return fmt.Errorf("status before entering %s: %w", mode, err)
		}
		if status.Mode == mode {
			return nil
		}
		var step string
		switch status.Mode {
		case protocol.Eden:
			step = `do3DENAction "MissionPreview"`
		case protocol.Preview:
			// Ending a mission whose clock has not started leaves the
			// preview paused with no debriefing, so wait for it first.
			if err := s.await(ctx, "the preview's clock to start", func() bool {
				started, err := s.exec(ctx, "time > 0")
				return err == nil && started == "true"
			}); err != nil {
				return err
			}
			step = `endMission "END1"`
		case protocol.Debrief:
			step = `(findDisplay 50) closeDisplay 1`
		default:
			// Not ErrCannotEnter: the case could have run, and the game
			// was somewhere the suite did not put it.
			return fmt.Errorf("the game is in mode %q, which the suite cannot leave to reach %s", status.Mode, mode)
		}
		if _, err := s.exec(ctx, step); err != nil {
			return fmt.Errorf("leaving %s for %s: %w", status.Mode, mode, err)
		}
		left := status.Mode
		if err := s.await(ctx, fmt.Sprintf("the game to leave %s after %s", left, step), func() bool {
			status, err := s.Bridge.Status(ctx, s.target())
			return err == nil && status.Mode != left
		}); err != nil {
			return err
		}
	}
	return fmt.Errorf("the game did not reach %s", mode)
}

func (s *gameSubject) await(ctx context.Context, what string, done func() bool) error {
	// By the clock, because a probe that gets no answer takes far longer
	// than the pause between probes.
	for started := s.Now(); s.Now().Sub(started) < transitionLimit; {
		if done() {
			return nil
		}
		if err := s.Sleep(ctx, pollInterval); err != nil {
			return err
		}
	}
	return fmt.Errorf("gave up waiting %s for %s", transitionLimit, what)
}

func (s *gameSubject) Dial(ctx context.Context) (transport.Conn, error) {
	ctx, cancel := context.WithTimeout(ctx, requestLimit)
	defer cancel()
	conn, _, err := s.Bridge.Dial(ctx, s.PID)
	if err != nil {
		return nil, err
	}
	s.holdsConnection = true
	return heldConn{conn, s}, nil
}

type heldConn struct {
	transport.Conn
	subject *gameSubject
}

func (c heldConn) Close() error {
	c.subject.holdsConnection = false
	return c.Conn.Close()
}

func (s *gameSubject) Advance(ctx context.Context, elapsed time.Duration) error {
	if elapsed <= 0 {
		return nil
	}
	return s.Sleep(ctx, elapsed)
}

func (s *gameSubject) Exchange(ctx context.Context, conn transport.Conn, body []byte, expectSilence bool) ([]byte, error) {
	limit := requestLimit
	if expectSilence {
		limit = silenceLimit
	}
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	if err := transport.WriteFrame(ctx, conn, body); err != nil {
		return nil, err
	}
	reply, err := transport.ReadFrame(ctx, conn)
	if expectSilence && errors.Is(err, context.DeadlineExceeded) {
		return nil, conformance.ErrNoReply
	}
	return reply, err
}
