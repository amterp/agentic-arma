package drive

import (
	"context"
	"errors"
	"fmt"

	"github.com/amterp/agentic-arma/internal/bridge/client"
	"github.com/amterp/agentic-arma/internal/bridge/protocol"
)

// OwnedPreview is a preview one command started and may therefore end.
type OwnedPreview struct {
	// Origin is the editor state the start was sent to.
	Origin client.Status
	// Serial is the preview's serial, known once the start is acknowledged.
	Serial int
	// Acknowledged is false when nothing reached the game.
	Acknowledged bool
}

// ErrNotOwnPreview means the game is in a preview other than the one the
// command started. Nothing was sent to it.
var ErrNotOwnPreview = errors.New("the game is in a preview this command did not start. Nothing was sent to it")

// PreviewStartOwned starts a preview from the editor state the caller read,
// and from no other: if the editor has changed since, nothing is sent. It
// returns once the preview has settled and its mission clock runs. The
// returned OwnedPreview is acknowledged as soon as the game accepted the
// start, also when the wait that follows fails.
func (d Driver) PreviewStartOwned(ctx context.Context, origin client.Status) (client.Status, OwnedPreview, error) {
	owned := OwnedPreview{Origin: origin}
	if origin.Mode != protocol.Eden {
		return origin, owned, &WrongState{origin.Mode, "a preview starts from the editor"}
	}
	started, err := Send[protocol.ActionRequest, protocol.PreviewStartReply](ctx, d, origin, protocol.PreviewStart, plain,
		protocol.PreviewState, protocol.MissionEnd, protocol.DebriefingClose)
	if err != nil {
		// A lost reply may have started a preview whose serial is unknown,
		// so there is still nothing this command may end.
		return origin, owned, err
	}
	owned.Serial, owned.Acknowledged = started.PreviewSerial+1, true
	sent := "the request to start a preview"
	var last *client.Status
	for {
		settled, seen, err := d.Settled(ctx, origin, protocol.Preview)
		if seen != nil {
			last = seen
		}
		if err != nil {
			return origin, owned, &Unconfirmed{sent, "the preview to start", last, err}
		}
		state, err := Send[protocol.ActionRequest, protocol.PreviewStateReply](ctx, d, settled, protocol.PreviewState, plain)
		if err == nil && state.PreviewSerial != owned.Serial {
			return origin, owned, &Unconfirmed{sent, "the preview it started", last, errors.New("the game is in a later preview than the one this request started")}
		}
		if err == nil && state.FromEditor && state.ClockStarted {
			return settled, owned, nil
		}
		if d.Deadline.Sub(d.Now()) <= pollInterval {
			return origin, owned, &Unconfirmed{sent, "the preview's mission clock to start", last, err}
		}
		if err := d.Sleep(ctx, pollInterval); err != nil {
			return origin, owned, &Unconfirmed{sent, "the preview's mission clock to start", last, err}
		}
	}
}

// PreviewEndOwned ends the preview the command started, or closes its
// debriefing, and returns once the editor has settled. It sends nothing to
// any other preview, to another game process, or to an editor that is
// already back.
func (d Driver) PreviewEndOwned(ctx context.Context, owned OwnedPreview) (client.Status, error) {
	status, err := d.Status(ctx)
	if err != nil {
		return client.Status{}, err
	}
	if !sameGame(owned.Origin, status) {
		return status, errors.New("another game process answered in place of the one the preview was started in. Nothing was sent to it")
	}
	if status.Mode == protocol.Eden {
		return status, nil
	}
	if status.Mode != protocol.Preview && status.Mode != protocol.Debrief {
		return status, &WrongState{status.Mode, "there is no preview or debriefing to end"}
	}
	state, err := Send[protocol.ActionRequest, protocol.PreviewStateReply](ctx, d, status, protocol.PreviewState, plain,
		protocol.MissionEnd, protocol.DebriefingClose)
	if err != nil {
		return status, err
	}
	if state.PreviewSerial != owned.Serial || !state.FromEditor {
		return status, fmt.Errorf("%w (it is preview %d; this command started preview %d)", ErrNotOwnPreview, state.PreviewSerial, owned.Serial)
	}
	if status.Mode == protocol.Debrief {
		return d.DebriefingClose(ctx, status, owned.Serial)
	}
	debriefing, err := d.MissionEnd(ctx, status, owned.Serial)
	if err != nil {
		return debriefing, err
	}
	editor, err := d.DebriefingClose(ctx, debriefing, owned.Serial)
	return editor, afterWrite(err, "the request to end the mission", "its debriefing to close", &debriefing)
}
