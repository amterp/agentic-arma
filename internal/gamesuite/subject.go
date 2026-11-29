package gamesuite

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/amterp/agentic-arma/internal/bridge/client"
	"github.com/amterp/agentic-arma/internal/bridge/conformance"
	"github.com/amterp/agentic-arma/internal/bridge/drive"
	"github.com/amterp/agentic-arma/internal/bridge/protocol"
	"github.com/amterp/agentic-arma/internal/bridge/transport"
)

const (
	requestLimit    = 10 * time.Second
	silenceLimit    = 3 * time.Second
	transitionLimit = 60 * time.Second
)

// gameSubject runs cases over the real pipe and moves the game between the
// editor, a preview and the debriefing with the same exec an agent would use.
type gameSubject struct {
	Options
	holdsConnection bool
	// owned is the editor state in which Eden was last confirmed to have
	// the run's own mission copy open.
	owned *client.Pin
}

// Admit keeps a case that needs the run's own mission from reaching any
// other. In the editor a request that changes anything must be bound to the
// very state that was confirmed; elsewhere, and for an operation that only
// reads, to the same game process, since the suite itself moved the game
// there from that state.
func (s *gameSubject) Admit(hello protocol.HelloReply, c conformance.WireCase) error {
	if !c.OwnMission {
		return nil
	}
	reads := slices.ContainsFunc(protocol.Operations, func(op protocol.Operation) bool {
		return op.Read && op.Name == c.Operation
	})
	if s.owned == nil || hello.Generation.Process != s.owned.Generation.Process ||
		(hello.Mode == protocol.Eden && !reads && hello.Generation != s.owned.Generation) {
		return errors.New("the game is no longer in the state in which Eden was confirmed to have the run's own mission open; nothing was sent")
	}
	return nil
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

func (s *gameSubject) driver() drive.Driver {
	return drive.Driver{Bridge: s.Bridge, PID: s.PID, Sleep: s.Sleep, Now: s.Now, Deadline: s.Now().Add(transitionLimit)}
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
		d := s.driver()
		status, err := d.Status(ctx)
		if err != nil {
			return fmt.Errorf("status before entering %s: %w", mode, err)
		}
		if status.Mode == mode {
			return nil
		}
		switch status.Mode {
		case protocol.Eden:
			_, err = d.PreviewStart(ctx)
		case protocol.Preview, protocol.Debrief:
			var state protocol.PreviewStateReply
			state, err = drive.Send[protocol.ActionRequest, protocol.PreviewStateReply](ctx, d, status, protocol.PreviewState,
				func(action protocol.Action) protocol.ActionRequest { return protocol.ActionRequest{Action: action} })
			switch {
			case err != nil:
			case status.Mode == protocol.Preview:
				_, err = d.MissionEnd(ctx, status, state.PreviewSerial)
			default:
				_, err = d.DebriefingClose(ctx, status, state.PreviewSerial)
			}
		default:
			// Not ErrCannotEnter: the case could have run, and the game
			// was somewhere the suite did not put it.
			return fmt.Errorf("the game is in mode %q, which the suite cannot leave to reach %s", status.Mode, mode)
		}
		if err != nil {
			return fmt.Errorf("leaving %s for %s: %w", status.Mode, mode, err)
		}
	}
	return fmt.Errorf("the game did not reach %s", mode)
}

// Await reads the game's status until it is in the mode, and for a preview
// until its mission clock runs. It sends nothing that changes the game.
func (s *gameSubject) Await(ctx context.Context, mode protocol.Mode) error {
	d := s.driver()
	var seen protocol.Mode
	for {
		status, err := d.Status(ctx)
		if err == nil {
			seen = status.Mode
		}
		if err == nil && status.Mode == mode {
			if mode != protocol.Preview {
				return nil
			}
			state, err := drive.Send[protocol.ActionRequest, protocol.PreviewStateReply](ctx, d, status, protocol.PreviewState,
				func(action protocol.Action) protocol.ActionRequest { return protocol.ActionRequest{Action: action} })
			if err == nil && state.ClockStarted {
				return nil
			}
		}
		if d.Deadline.Sub(d.Now()) <= awaitInterval || d.Sleep(ctx, awaitInterval) != nil {
			return fmt.Errorf("the game did not reach %s within the time allowed; it was last seen in %q", mode, seen)
		}
	}
}

const awaitInterval = 250 * time.Millisecond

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

// ownsMission reports whether Eden has open the mission folder this run
// made, compared as files so that two spellings of one folder agree.
func (s *gameSubject) ownsMission(ctx context.Context) (bool, string) {
	s.owned = nil
	if s.OwnMissionDir == "" {
		return false, ""
	}
	if err := s.Enter(ctx, protocol.Eden); err != nil {
		return false, err.Error()
	}
	d := s.driver()
	status, err := d.Status(ctx)
	if err != nil {
		return false, err.Error()
	}
	mission, err := drive.Send[protocol.ActionRequest, protocol.EdenMissionReply](ctx, d, status, protocol.EdenMission,
		func(action protocol.Action) protocol.ActionRequest { return protocol.ActionRequest{Action: action} })
	if err != nil {
		return false, err.Error()
	}
	// The mission files are compared, never the folders: Eden may name the
	// folder through a junction.
	own, errOwn := os.Stat(filepath.Join(s.OwnMissionDir, "mission.sqm"))
	open, errOpen := os.Stat(filepath.Join(mission.MissionDir, "mission.sqm"))
	if errOwn != nil || errOpen != nil || !os.SameFile(own, open) {
		return false, fmt.Sprintf("Eden reports the mission folder %q, which is not the copy at %q", mission.MissionDir, s.OwnMissionDir)
	}
	pin := client.PinOf(status)
	s.owned = &pin
	return true, ""
}
