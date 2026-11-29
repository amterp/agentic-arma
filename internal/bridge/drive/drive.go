// Package drive moves the game between the editor, a preview and its
// debriefing with the bridge's typed operations, and waits for each move to
// finish. A command, the game suite and a test all take the same steps.
package drive

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/amterp/agentic-arma/internal/bridge/client"
	"github.com/amterp/agentic-arma/internal/bridge/protocol"
)

const (
	requestLimit = 10 * time.Second
	pollInterval = 250 * time.Millisecond
)

type Driver struct {
	Bridge client.Client
	PID    uint32
	Sleep  func(context.Context, time.Duration) error
	Now    func() time.Time
	// Deadline covers every request and wait the driver makes.
	Deadline time.Time
	// Expect guards every write the driver sends from the editor: the
	// addon does nothing unless the editor is still in this state.
	Expect *protocol.Expect
}

// Expecting returns a driver whose editor writes are guarded by the state
// the reply describes, so a load or an edit made since stops the write.
func (d Driver) Expecting(state protocol.EdenStateReply) Driver {
	d.Expect = &protocol.Expect{MissionDir: &state.MissionDir, LoadSerial: &state.LoadSerial, ChangeSerial: &state.ChangeSerial}
	return d
}

// Unconfirmed means the game acknowledged a request and was not then seen
// to reach the state the request leads to. The request is not sent again.
type Unconfirmed struct {
	Sent    string
	Waiting string
	// Last is the last state the game reported, if it reported any.
	Last *client.Status
	Err  error
}

func (e *Unconfirmed) Error() string {
	last := "the game did not report its state afterward"
	if e.Last != nil {
		last = fmt.Sprintf("the game last reported %s, editor generation %s", e.Last.Mode, e.Last.Generation.Session)
	}
	text := fmt.Sprintf("the game acknowledged %s, and the wait for %s ended first; %s", e.Sent, e.Waiting, last)
	if e.Err != nil {
		text += ": " + e.Err.Error()
	}
	return text
}

func (e *Unconfirmed) Unwrap() error { return e.Err }

// Rejected means the addon refused a request and did nothing.
type Rejected struct {
	Operation, Message string
	// TooLarge marks a read whose reply did not fit one message.
	TooLarge bool
}

func (e *Rejected) Error() string {
	return fmt.Sprintf("the game rejected %s and did nothing: %s", e.Operation, e.Message)
}

// WrongState means the game was not where the step starts. Nothing was sent.
type WrongState struct {
	Mode protocol.Mode
	Need string
}

func (e *WrongState) Error() string {
	return fmt.Sprintf("the game is in %q; %s. Nothing was sent", e.Mode, e.Need)
}

func (d Driver) target(pin *client.Pin, needs ...protocol.Operation) (client.Target, error) {
	limit := min(requestLimit, d.Deadline.Sub(d.Now()))
	if limit < client.MinExecTimeout {
		return client.Target{}, context.DeadlineExceeded
	}
	return client.Target{PID: d.PID, Timeout: limit, Pin: pin, Needs: needs}, nil
}

func (d Driver) Status(ctx context.Context) (client.Status, error) {
	target, err := d.target(nil)
	if err != nil {
		return client.Status{}, err
	}
	return d.Bridge.Status(ctx, target)
}

// Send sends one typed operation to the state the status describes. A
// rejection comes back as *Rejected.
func Send[Request, Reply any](ctx context.Context, d Driver, status client.Status, op protocol.Operation, build func(protocol.Action) Request, needs ...protocol.Operation) (Reply, error) {
	pin := client.PinOf(status)
	var none Reply
	target, err := d.target(&pin, needs...)
	if err != nil {
		return none, err
	}
	if status.Mode == protocol.Eden && !op.Read {
		target.Expect = d.Expect
	}
	done, err := client.Do[Request, Reply](ctx, d.Bridge, target, op, build)
	if err != nil {
		return none, err
	}
	// A reply too large to send says the operation ran.
	if done.Result.Outcome == protocol.ResultTooLarge && !op.Read {
		return none, &client.Indeterminate{ID: done.Result.ID, Err: fmt.Errorf("the game ran %s and its reply was too large to send: %s", op.Name, done.Result.Message)}
	}
	if done.Result.Outcome != protocol.Completed {
		return none, &Rejected{Operation: op.Name, Message: done.Result.Message, TooLarge: done.Result.Outcome == protocol.ResultTooLarge}
	}
	return done.Reply, nil
}

func plain(action protocol.Action) protocol.ActionRequest {
	return protocol.ActionRequest{Action: action}
}

// Settled waits until the game that origin describes reports the wanted
// mode twice in a row with one generation. One answer is not enough: the
// game passes through a mode several times while it loads, and a request
// written for the first pass is rejected on the second. Another game
// process answering in its place never counts.
func (d Driver) Settled(ctx context.Context, origin client.Status, want protocol.Mode) (client.Status, *client.Status, error) {
	var previous, last *client.Status
	for {
		status, err := d.Status(ctx)
		if errors.Is(err, context.DeadlineExceeded) && !d.Now().Before(d.Deadline) {
			return client.Status{}, last, err
		}
		if err == nil {
			last = &status
			if !sameGame(origin, status) {
				return client.Status{}, last, errors.New("another game process answered in place of the one the request was sent to")
			}
			if status.Mode == want && previous != nil && client.PinOf(*previous) == client.PinOf(status) {
				return status, last, nil
			}
			previous = &status
		} else {
			previous = nil
		}
		if d.Deadline.Sub(d.Now()) <= pollInterval {
			return client.Status{}, last, context.DeadlineExceeded
		}
		if err := d.Sleep(ctx, pollInterval); err != nil {
			return client.Status{}, last, err
		}
	}
}

func sameGame(a, b client.Status) bool {
	return a.PID == b.PID && a.Generation.Process == b.Generation.Process
}

// afterWrite turns a failure that follows an acknowledged request into
// one that says so: the command changed the game and did not finish.
func afterWrite(err error, sent, waiting string, last *client.Status) error {
	var lost *client.Indeterminate
	var unconfirmed *Unconfirmed
	if err == nil || errors.As(err, &lost) || errors.As(err, &unconfirmed) {
		return err
	}
	return &Unconfirmed{sent, waiting, last, err}
}

// PreviewStart starts a preview from the editor and returns once that
// preview has settled and its mission clock runs.
func (d Driver) PreviewStart(ctx context.Context) (client.Status, error) {
	status, err := d.Status(ctx)
	if err != nil {
		return client.Status{}, err
	}
	status, _, err = d.PreviewStartFrom(ctx, status)
	return status, err
}

const (
	OriginConfirmed = "confirmed"
	OriginUnknown   = "unknown"
)

// Started is the preview a start request asked for. Serial and RequestID
// name it to PreviewEndOf.
type Started struct {
	Serial    int
	RequestID string
	// Origin is OriginConfirmed when the addon says this request started
	// the running preview, and OriginUnknown when the addon is too old to
	// say. It is empty when the start did not get that far.
	Origin string
}

// NotOwnPreview means the addon does not name the caller's request as the
// one that started the running preview. Nothing was sent to that preview.
type NotOwnPreview struct{ RequestID, Named string }

func (e *NotOwnPreview) Error() string {
	started := "no bridge request started it"
	if e.Named != "" {
		started = fmt.Sprintf("request %s started it", e.Named)
	}
	return fmt.Sprintf("the running preview is not the one request %s asked for: %s. It was left alone", e.RequestID, started)
}

func tellsOrigin(status client.Status) bool {
	return slices.Contains(status.Capabilities, protocol.PreviewOrigin.Capability)
}

// ownPreview reports whether the addon names the request as the one that
// started the preview with the serial. It reads under the status the
// caller's next request is pinned to.
func (d Driver) ownPreview(ctx context.Context, status client.Status, serial int, requestID string) error {
	origin, err := Send[protocol.ActionRequest, protocol.PreviewOriginReply](ctx, d, status, protocol.PreviewOrigin, plain)
	if err != nil {
		return err
	}
	if origin.PreviewSerial != serial || origin.StartRequestID != requestID {
		return &NotOwnPreview{RequestID: requestID, Named: origin.StartRequestID}
	}
	return nil
}

// PreviewStartFrom starts a preview from the editor state the status
// describes. The preview it returns is named also when the wait for it
// fails, so the caller can still end it; a preview some other start made is
// never named.
func (d Driver) PreviewStartFrom(ctx context.Context, status client.Status) (client.Status, Started, error) {
	if status.Mode != protocol.Eden {
		return status, Started{}, &WrongState{status.Mode, "a preview starts from the editor"}
	}
	reply, err := Send[protocol.ActionRequest, protocol.PreviewStartReply](ctx, d, status, protocol.PreviewStart, plain,
		protocol.PreviewState, protocol.MissionEnd, protocol.DebriefingClose)
	if err != nil {
		return status, Started{}, err
	}
	started := Started{Serial: reply.PreviewSerial + 1, RequestID: reply.ID}
	sent := "the request to start a preview"
	var last *client.Status
	for {
		settled, seen, err := d.Settled(ctx, status, protocol.Preview)
		if seen != nil {
			last = seen
		}
		if err != nil {
			return status, started, &Unconfirmed{sent, "the preview to start", last, err}
		}
		state, err := Send[protocol.ActionRequest, protocol.PreviewStateReply](ctx, d, settled, protocol.PreviewState, plain)
		if err == nil && state.PreviewSerial != started.Serial {
			return status, started, &Unconfirmed{sent, "the preview it started", last, errors.New("the game is in a later preview than the one this request started")}
		}
		if err == nil && started.Origin == "" {
			switch {
			case !tellsOrigin(settled):
				started.Origin = OriginUnknown
			default:
				err = d.ownPreview(ctx, settled, started.Serial, started.RequestID)
				var other *NotOwnPreview
				if errors.As(err, &other) {
					return status, Started{RequestID: started.RequestID}, err
				}
				if err == nil {
					started.Origin = OriginConfirmed
				}
			}
		}
		if err == nil && state.FromEditor && state.ClockStarted {
			return settled, started, nil
		}
		if d.Deadline.Sub(d.Now()) <= pollInterval {
			return status, started, &Unconfirmed{sent, "the preview's mission clock to start", last, err}
		}
		if err := d.Sleep(ctx, pollInterval); err != nil {
			return status, started, &Unconfirmed{sent, "the preview's mission clock to start", last, err}
		}
	}
}

// OtherPreview means the game is in a preview other than the one the
// caller asked to end. Nothing was sent to it.
type OtherPreview struct{ Running, Asked int }

func (e *OtherPreview) Error() string {
	return fmt.Sprintf("the game is in preview %d, and this command was asked to end preview %d. Nothing was sent", e.Running, e.Asked)
}

// PreviewEnd ends the preview the game is in, or closes its debriefing, and
// returns once the editor has settled. It acts only on a preview started
// from the editor, and only on the one it first saw.
func (d Driver) PreviewEnd(ctx context.Context) (client.Status, error) {
	return d.PreviewEndOf(ctx, Owned{})
}

// Owned names the one preview a caller may end. A zero field is not
// checked.
type Owned struct {
	Serial int
	// Process is the process generation of the game the preview was
	// started in. A process ID can be reused, and a new game counts its
	// previews from one again.
	Process string
	// RequestID is the preview_start request that asked for the preview.
	// With it, the addon must name that request as the preview's origin,
	// and an addon too old to say ends nothing.
	RequestID string
}

// OriginUnchecked means the caller named a request and the addon cannot
// say which request started a preview. Nothing was sent.
type OriginUnchecked struct{}

func (e *OriginUnchecked) Error() string {
	return "the addon in the game is older than this program and cannot say which request started the preview. Nothing was sent"
}

// OtherProcess means the game answering is not the process the caller's
// preview was started in. Nothing was sent to it.
type OtherProcess struct{}

func (e *OtherProcess) Error() string {
	return "another game process answers where the preview was started. Nothing was sent"
}

// PreviewEndOf is PreviewEnd for one preview: it leaves any other alone.
// Every check is made on the status its requests are then pinned to.
func (d Driver) PreviewEndOf(ctx context.Context, owned Owned) (client.Status, error) {
	serial := owned.Serial
	status, err := d.Status(ctx)
	if err != nil {
		return client.Status{}, err
	}
	if owned.Process != "" && status.Generation.Process != owned.Process {
		return status, &OtherProcess{}
	}
	if status.Mode != protocol.Preview && status.Mode != protocol.Debrief {
		return status, &WrongState{status.Mode, "there is no preview or debriefing to end"}
	}
	state, err := Send[protocol.ActionRequest, protocol.PreviewStateReply](ctx, d, status, protocol.PreviewState, plain,
		protocol.MissionEnd, protocol.DebriefingClose)
	if err != nil {
		return status, err
	}
	if serial != 0 && state.PreviewSerial != serial {
		return status, &OtherPreview{Running: state.PreviewSerial, Asked: serial}
	}
	// own is checked again under every status a later request is pinned
	// to, since another preview can replace this one between two steps.
	own := func(status client.Status) error { return nil }
	if owned.RequestID != "" {
		if !tellsOrigin(status) {
			return status, &OriginUnchecked{}
		}
		own = func(status client.Status) error {
			return d.ownPreview(ctx, status, state.PreviewSerial, owned.RequestID)
		}
		if err := own(status); err != nil {
			return status, err
		}
	}
	if !state.FromEditor {
		return status, errors.New("the game is playing a mission that was not started from the editor, which this command leaves alone. Nothing was sent")
	}
	if status.Mode == protocol.Debrief {
		return d.DebriefingClose(ctx, status, state.PreviewSerial)
	}
	debriefing, err := d.missionEnd(ctx, status, state.PreviewSerial, own)
	if err != nil || debriefing.Mode == protocol.Eden {
		// A preview whose player had died goes back with no debriefing.
		return debriefing, err
	}
	// The mission has ended, so nothing from here on may read as
	// "nothing was sent".
	if err := own(debriefing); err != nil {
		return debriefing, afterWrite(err, "the request to end the mission", "its debriefing to close", &debriefing)
	}
	editor, err := d.DebriefingClose(ctx, debriefing, state.PreviewSerial)
	return editor, afterWrite(err, "the request to end the mission", "its debriefing to close", &debriefing)
}

// MissionEnd ends the preview with the given serial and returns once its
// debriefing has settled, or once the editor has when the game was showing
// the player's death and goes back with no debriefing.
func (d Driver) MissionEnd(ctx context.Context, status client.Status, serial int) (client.Status, error) {
	return d.missionEnd(ctx, status, serial, func(client.Status) error { return nil })
}

// missionEnd checks own under each new status before it asks again.
func (d Driver) missionEnd(ctx context.Context, status client.Status, serial int, own func(client.Status) error) (client.Status, error) {
	build := func(action protocol.Action) protocol.PreviewRequest {
		return protocol.PreviewRequest{Action: action, PreviewSerial: serial}
	}
	origin := status
	next, waiting := protocol.Debrief, "the debriefing"
	for {
		reply, err := Send[protocol.PreviewRequest, protocol.MissionEndReply](ctx, d, status, protocol.MissionEnd, build)
		if err != nil {
			return status, err
		}
		if reply.DeathScreenClosed {
			next, waiting = protocol.Eden, "the editor, after the player's death screen was closed"
		}
		if reply.Ended {
			break
		}
		// The addon did nothing because the mission clock has not started.
		if d.Deadline.Sub(d.Now()) <= pollInterval {
			return status, fmt.Errorf("the preview's mission clock had not started by the deadline, so the mission was not ended: %w", context.DeadlineExceeded)
		}
		if err := d.Sleep(ctx, pollInterval); err != nil {
			return status, err
		}
		if status, err = d.Status(ctx); err != nil {
			return status, err
		}
		if !sameGame(origin, status) {
			return status, errors.New("another game process answered in place of the one the preview was in. Nothing was sent to it")
		}
		if err := own(status); err != nil {
			return status, err
		}
	}
	settled, last, err := d.Settled(ctx, origin, next)
	if err != nil {
		return status, &Unconfirmed{"the request to end the mission", waiting, last, err}
	}
	return settled, nil
}

// DebriefingClose closes the debriefing of the preview with the given
// serial and returns once the editor has settled.
func (d Driver) DebriefingClose(ctx context.Context, status client.Status, serial int) (client.Status, error) {
	build := func(action protocol.Action) protocol.PreviewRequest {
		return protocol.PreviewRequest{Action: action, PreviewSerial: serial}
	}
	if _, err := Send[protocol.PreviewRequest, protocol.Result](ctx, d, status, protocol.DebriefingClose, build); err != nil {
		return status, err
	}
	settled, last, err := d.Settled(ctx, status, protocol.Eden)
	if err != nil {
		return status, &Unconfirmed{"the request to close the debriefing", "the editor", last, err}
	}
	return settled, nil
}

// EditorState reads what the addon knows about the mission Eden holds.
func (d Driver) EditorState(ctx context.Context, status client.Status, needs ...protocol.Operation) (protocol.EdenStateReply, error) {
	return Send[protocol.ActionRequest, protocol.EdenStateReply](ctx, d, status, protocol.EdenState, plain, needs...)
}

// NotOpened means the engine's loader refused the scenario name and the
// editor still holds what it held.
type NotOpened struct{ Scenario string }

func (e *NotOpened) Error() string {
	return fmt.Sprintf("the game's loader refused %q and the editor still holds the mission it had", e.Scenario)
}

// OpenMission has Eden load a mission from the profile's missions folder
// and returns the editor state once the load has settled. The driver must
// be guarded: opening a mission drops whatever the editor held.
func (d Driver) OpenMission(ctx context.Context, status client.Status, scenario string) (protocol.EdenStateReply, client.Status, error) {
	if d.Expect == nil || d.Expect.LoadSerial == nil {
		return protocol.EdenStateReply{}, status, errors.New("opening a mission needs the editor state it replaces")
	}
	before := *d.Expect.LoadSerial
	build := func(action protocol.Action) protocol.EdenOpenMissionRequest {
		return protocol.EdenOpenMissionRequest{Action: action, Scenario: scenario}
	}
	reply, err := Send[protocol.EdenOpenMissionRequest, protocol.EdenOpenMissionReply](ctx, d, status, protocol.EdenOpenMission, build)
	if err != nil {
		return protocol.EdenStateReply{}, status, err
	}
	if !reply.Accepted {
		return protocol.EdenStateReply{}, status, &NotOpened{scenario}
	}
	sent, waiting := "the request to open "+scenario, "the editor to load it"
	d.Expect = nil
	var last *client.Status
	for {
		settled, seen, err := d.Settled(ctx, status, protocol.Eden)
		if seen != nil {
			last = seen
		}
		if err != nil {
			return protocol.EdenStateReply{}, status, &Unconfirmed{sent, waiting, last, err}
		}
		state, err := d.EditorState(ctx, settled)
		if err == nil && state.LoadSerial > before {
			return state, settled, nil
		}
		if d.Deadline.Sub(d.Now()) <= pollInterval {
			return protocol.EdenStateReply{}, status, &Unconfirmed{sent, waiting, last, err}
		}
		if err := d.Sleep(ctx, pollInterval); err != nil {
			return protocol.EdenStateReply{}, status, &Unconfirmed{sent, waiting, last, err}
		}
	}
}

// Ending is how the mission of one preview ended, as far as the game says.
type Ending struct {
	// Ended is false while the mission runs.
	Ended bool
	// Failed tells a mission the engine ended as failed from one it ended
	// as completed.
	Failed bool
	// Name is the ending's name as the mission's script gave it.
	Name string
	// MissionTimeS is the mission clock, as `time toFixed 3`: at the ending
	// for a completed mission, and at this reading for a failed or running
	// one.
	MissionTimeS string
	// Mode is where the game was when it was read.
	Mode protocol.Mode
	// PlayerKilled is set while the mission runs on after the player's death.
	PlayerKilled bool
	// Paused is whether the game said its simulation was paused.
	Paused bool
}

// EndingUnknown means the game could not say how the caller's preview
// ended: it is somewhere that keeps no account of that preview.
type EndingUnknown struct{ Why string }

func (e *EndingUnknown) Error() string { return e.Why }

// killedEndType is what the engine's missionEnd reports from the player's
// death on, though the mission has not ended.
const killedEndType = "KILLED"

// EndingOf reads how the owned preview's mission ended, and changes nothing.
// A completed mission is known by the engine's Ended event, which the addon
// keeps with the preview's serial and start request, so it is read wherever
// the game has gone since. A failed mission raises no event and stays in the
// preview, where only the engine's own account of the running mission shows
// it; that account is trusted only while the addon says the preview is the
// caller's.
func (d Driver) EndingOf(ctx context.Context, owned Owned) (Ending, error) {
	status, err := d.Status(ctx)
	if err != nil {
		return Ending{}, err
	}
	if owned.Process != "" && status.Generation.Process != owned.Process {
		return Ending{}, &EndingUnknown{"another game process answers where the preview was started"}
	}
	if !slices.Contains(protocol.MissionEnding.Modes, status.Mode) {
		return Ending{}, &EndingUnknown{fmt.Sprintf("the game is in %q, where it keeps no account of the preview", status.Mode)}
	}
	reply, err := Send[protocol.ActionRequest, protocol.MissionEndingReply](ctx, d, status, protocol.MissionEnding, plain)
	if err != nil {
		return Ending{}, err
	}
	ending := Ending{Mode: status.Mode, MissionTimeS: reply.MissionTimeS, Paused: status.Paused}
	if reply.EndedSerial == owned.Serial && reply.EndedRequestID == owned.RequestID {
		ending.Ended, ending.Name, ending.MissionTimeS = true, reply.EndedEndType, reply.EndedTimeS
		return ending, nil
	}
	if status.Mode != protocol.Preview || reply.PreviewSerial != owned.Serial {
		return Ending{}, &EndingUnknown{fmt.Sprintf("the game is in %q and recorded no ending for the preview", status.Mode)}
	}
	if err := d.ownPreview(ctx, status, owned.Serial, owned.RequestID); errors.As(err, new(*NotOwnPreview)) {
		return Ending{}, &EndingUnknown{err.Error()}
	} else if err != nil {
		return Ending{}, err
	}
	switch {
	case reply.Failed:
		ending.Ended, ending.Failed, ending.Name = true, true, reply.EndType
	case reply.EndType == killedEndType:
		ending.PlayerKilled = true
	}
	return ending, nil
}
