// Package bridgetest builds the real transport with a fake game and in-memory pipe.
package bridgetest

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/amterp/agentic-arma/internal/bridge/client"
	"github.com/amterp/agentic-arma/internal/bridge/protocol"
	"github.com/amterp/agentic-arma/internal/bridge/transport"
)

const EngineOutputBytes = 20_480
const CallbackSlots = 100
const PID = 42

// MatchingResolution is getResolution's value on a 1920x1080 screen with a
// profile made for it.
const MatchingResolution = `[1920,1080,1056,792,1.77778,0.55,0.75,1.33333,false,0.8]`

// MainMenu is the menu the game returns to when the editor closes.
const MainMenu = protocol.Mode("main_menu")

type Game struct {
	Clock         *Clock
	Extension     *transport.Extension
	OutputBytes   int
	Version       string
	Paused        bool
	FramesStopped bool
	Evaluate      func(string) Result
	// Resolution is the value of getResolution, as the game writes it.
	Resolution string
	// Capabilities, when set, replaces the full list in the hello, as an
	// older addon would send.
	Capabilities []string
	// AgentCameraActive is whether the fake's main view is on the agent camera.
	AgentCameraActive bool
	Eden              Editor
	Mission           Mission
	// Config is the game's config tree and Info what game_info reports.
	Config ConfigClass
	Info   protocol.GameInfoReply
	// Functions is the game's list of registered functions.
	Functions []Function
	// ConfigEntriesPerPage, when set, ends a config page after that many
	// entries, as the addon's time budget does.
	ConfigEntriesPerPage int

	mu        sync.Mutex
	freed     chan struct{} // open while a client holds the pipe
	served    net.Conn
	queue     int
	delivered int
	nextID    int

	mode         protocol.Mode
	generation   protocol.Generation
	replacements int
	sequence     int
	hello        negotiation
	partial      assembly
	aborted      func()
	playthrough  playthroughRecording
	cameraShot   *cameraShot
	// Units are the mission's units besides the player, by the name of
	// the variable that holds each.
	Units map[string]Unit
}

type Result struct {
	Type              string
	Value             *string
	LoseReply         bool
	Aborted           bool
	Errors            []protocol.ScriptError
	ErrorsUnavailable bool
}

type negotiation struct {
	id, connection string
	started        time.Time
}

type assembly struct {
	ticket, connection string
	body               string
}

func NewGame() *Game {
	clock := NewClock()
	g := &Game{Clock: clock, OutputBytes: EngineOutputBytes, Version: protocol.Version, Resolution: MatchingResolution}
	g.Extension = transport.NewExtension("game-1", clock.WithTimeout, func() { g.QueueCallback() })
	g.Eden = newEditor()
	g.Config, g.Info = newConfig(), newGameInfo()
	g.Functions = newFunctions()
	g.Enter(protocol.Eden)
	return g
}

func (g *Game) Client() client.Client {
	return client.Client{Dial: g.Dial, Clock: g.Clock, NewID: func() string {
		g.mu.Lock()
		defer g.mu.Unlock()
		g.nextID++
		return "request-" + strconv.Itoa(g.nextID)
	}}
}

func (g *Game) Dial(ctx context.Context, pid uint32) (transport.Conn, uint32, error) {
	if err := ctx.Err(); err != nil {
		return nil, 0, err
	}
	if (pid != 0 && pid != PID) || g.mode == MainMenu {
		return nil, 0, client.ErrUnavailable
	}
	// Like the real client, wait for the pipe while another client holds
	// it: the server frees it a moment after that client closes.
	for {
		g.mu.Lock()
		freed := g.freed
		if freed == nil {
			break
		}
		g.mu.Unlock()
		select {
		case <-freed:
		case <-ctx.Done():
			return nil, PID, client.ErrBusy
		}
	}
	defer g.mu.Unlock()
	freed := make(chan struct{})
	g.freed = freed
	left, right := net.Pipe()
	g.served = left
	go func() {
		g.Extension.Serve(context.Background(), memoryPipe{left})
		g.mu.Lock()
		g.freed = nil
		g.mu.Unlock()
		close(freed)
	}()
	return memoryPipe{right}, PID, nil
}

type memoryPipe struct{ net.Conn }

func (p memoryPipe) ReadContext(ctx context.Context, b []byte) (int, error) {
	return p.io(ctx, func() (int, error) { return p.Read(b) })
}

func (p memoryPipe) WriteContext(ctx context.Context, b []byte) (int, error) {
	return p.io(ctx, func() (int, error) { return p.Write(b) })
}

func (p memoryPipe) io(ctx context.Context, op func() (int, error)) (int, error) {
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	stop := context.AfterFunc(ctx, func() { _ = p.Close() })
	defer stop()
	n, err := op()
	if ctx.Err() != nil {
		return n, ctx.Err()
	}
	return n, err
}

func (g *Game) Enter(mode protocol.Mode) {
	if mode == protocol.Preview {
		// The editor announces every preview, and one no request started
		// replaces whatever an earlier request left announced.
		g.Eden.previewCandidate = ""
	}
	g.enter(mode)
}

// enterPreview is a preview the editor announces while the request's own
// start call runs.
func (g *Game) enterPreview(requestID string) {
	g.Eden.previewCandidate = requestID
	g.enter(protocol.Preview)
}

func (g *Game) enter(mode protocol.Mode) {
	g.finishCameraShot(protocol.CameraSceneChanged)
	// Every change of mode unloads the mission's display, which is where
	// the addon's recorder closes.
	g.closeRecording()
	switch mode {
	case protocol.Preview:
		g.Eden.previewSerial++
		g.Eden.previewOrigin, g.Eden.previewCandidate = g.Eden.previewCandidate, ""
		g.Eden.fromEditor = g.mode == protocol.Eden
		g.Eden.clockStarted = !g.Eden.HoldClock
		g.startMission()
	case protocol.Debrief:
	default:
		g.Eden.fromEditor = false
	}
	g.mode = mode
	if mode == MainMenu {
		// The addon stops its pipe server when the editor closes.
		g.mu.Lock()
		if g.served != nil {
			_ = g.served.Close()
		}
		g.mu.Unlock()
	}
	g.sequence++
	g.generation = protocol.Generation{
		Process: g.Extension.Generation() + strings.Repeat("+", g.replacements), Session: strconv.Itoa(g.sequence),
	}
	g.hello = negotiation{}
	g.partial = assembly{}
	if mode == protocol.Preview || mode == protocol.SinglePlay {
		g.openRecording()
	}
}

// Scripts the conformance cases send that the fake acts on as the editor
// does: one starts a preview with no bridge request, the other makes the
// editor's next preview start come to nothing.
const (
	StartPreviewScript      = `do3DENAction "MissionPreview"; nil`
	CancelNextPreviewScript = `aarma_case_cancelled = false; aarma_case_cancel = add3DENEventHandler ["OnBeforeMissionPreview", {aarma_case_cancelled = true; remove3DENEventHandler ["OnBeforeMissionPreview", aarma_case_cancel]; true}]; nil`
	// PreviewCancelledScript reads whether that handler has run.
	PreviewCancelledScript = `aarma_case_cancelled`
)

// ReplaceProcess stands for the game exiting and another starting under the
// same process ID: a new process generation, in the editor, counting
// previews from zero again.
func (g *Game) ReplaceProcess() {
	g.replacements++
	g.Eden.previewSerial = 0
	g.Eden.previewCandidate, g.Eden.previewOrigin = "", ""
	g.Eden.ended = ended{}
	g.Enter(protocol.Eden)
}

func (g *Game) QueueCallback() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.queue == CallbackSlots {
		return -1
	}
	g.queue++
	return CallbackSlots - g.queue
}

func (g *Game) DeliveredCallbacks() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.delivered
}

func (g *Game) DropCallbacks() {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.queue = 0
}

func (g *Game) Frame() {
	g.tickMission()
	if g.FramesStopped {
		return
	}
	g.mu.Lock()
	delivered := g.queue
	g.queue = 0
	if g.mode.Supported() {
		g.delivered += delivered
	}
	g.mu.Unlock()
	if !g.mode.Supported() {
		return
	}
	if g.aborted != nil {
		g.aborted()
		g.aborted = nil
	}
	g.advanceCameraShot()
	for range delivered {
		g.pump()
	}
	g.pump()
}

func (g *Game) pump() {
	for range 4 {
		if g.cameraShot != nil {
			return
		}
		chunk, ok := g.Extension.Call("poll", nil, g.OutputBytes)
		if !ok || chunk == "" {
			return
		}
		parts := strings.SplitN(chunk, ":", 4)
		if len(parts) != 4 || len(parts[2]) != 2 {
			panic("invalid extension chunk")
		}
		ticket, connection, flags, piece := parts[0], parts[1], parts[2], parts[3]
		if flags[0] == '1' {
			g.partial = assembly{ticket: ticket, connection: connection}
		}
		if ticket != g.partial.ticket || connection != g.partial.connection {
			continue
		}
		g.partial.body += piece
		if flags[1] == '1' {
			body := g.partial.body
			g.partial = assembly{}
			g.dispatch(ticket, connection, []byte(body))
		}
	}
}

func (g *Game) dispatch(ticket, connection string, body []byte) {
	var header protocol.Header
	if err := json.Unmarshal(body, &header); err != nil || header.ID == "" || len(header.ID) > 64 || body[0] != '{' {
		g.reply(ticket, struct{}{})
		return
	}
	response := protocol.Header{Version: g.Version, Operation: header.Operation, ID: header.ID}
	if header.Operation == protocol.Status.Name {
		reply := protocol.HelloReply{Header: response, Mode: g.mode, Capabilities: []string{}, Paused: g.Paused || g.missionStopped()}
		if header.Version == g.Version {
			g.hello = negotiation{header.ID, connection, g.Clock.Now()}
			reply.Generation = g.generation
			reply.Capabilities = g.capabilities()
			reply.RecordingID = g.playthrough.id
		}
		g.reply(ticket, reply)
		return
	}
	op, served := g.operation(header.Operation)
	if header.Version != g.Version || !served {
		g.reply(ticket, protocol.ExecReply{Header: response, Outcome: protocol.Rejected,
			Message: "unsupported operation or protocol version"})
		return
	}
	hello := g.hello
	g.hello = negotiation{}
	if op.Name != protocol.Exec.Name {
		g.operate(ticket, connection, hello, op, response, body)
		return
	}
	request, err := protocol.Decode[protocol.ExecRequest](body)
	if err == nil {
		err = g.admit(hello, connection, request.Action, op)
	}
	if err == nil && request.Script == "" {
		err = errors.New("invalid script or unsupported game state")
	}
	if err != nil {
		g.reply(ticket, protocol.ExecReply{Header: response, Outcome: protocol.Rejected, Message: err.Error()})
		return
	}
	if _, ok := g.Extension.Call("claim", []string{ticket}, g.OutputBytes); !ok {
		return
	}
	result, answered := g.missionAnswer(request.Script)
	if request.Script == client.ResolutionScript {
		value := g.Resolution
		result, answered = Result{Type: "ARRAY", Value: &value}, true
	}
	if request.Script == `do3DENAction "Undo"; nil` && g.mode == protocol.Eden && g.Eden.undoDelete != nil {
		g.Eden.undoDelete()
		g.Eden.changeSerial++
		result, answered = Result{Type: "nil"}, true
	}
	if g.mode == protocol.Eden {
		switch request.Script {
		case StartPreviewScript:
			// A start no request made: the editor announces it under no
			// request's name.
			g.Enter(protocol.Preview)
			result, answered = Result{Type: "nil"}, true
		case CancelNextPreviewScript:
			g.Eden.cancelNextPreview, g.Eden.previewCancelled = true, false
			result, answered = Result{Type: "nil"}, true
		case PreviewCancelledScript:
			value := strconv.FormatBool(g.Eden.previewCancelled)
			result, answered = Result{Type: "BOOL", Value: &value}, true
		}
	}
	if !answered {
		if g.Evaluate == nil {
			panic("fake game evaluated an unexpected script")
		}
		result = g.Evaluate(request.Script)
	}
	if result.LoseReply {
		return
	}
	reply := protocol.ExecReply{Header: response, Outcome: protocol.Completed,
		SQFType: result.Type, Value: result.Value, ScriptError: protocol.NoErrorsObserved, Errors: result.Errors}
	switch {
	case len(reply.Errors) > 0:
		reply.ScriptError = protocol.ErrorsObserved
	case result.ErrorsUnavailable:
		reply.ScriptError = protocol.ErrorsUnavailable
	}
	if result.Aborted {
		reply.Outcome = protocol.Aborted
		g.aborted = func() { g.reply(ticket, reply) }
		return
	}
	g.reply(ticket, reply)
}

func (g *Game) admit(hello negotiation, connection string, request protocol.Action, op protocol.Operation) error {
	switch {
	case hello.id != request.ID || hello.connection != connection:
		return errors.New("request requires a fresh hello on this connection")
	case request.Generation != g.generation:
		return errors.New("game or editor generation changed")
	case request.RemainingMs < 1 || request.RemainingMs > protocol.MaxTimeoutMs ||
		g.Clock.Now().Sub(hello.started)+16*time.Millisecond >= time.Duration(request.RemainingMs)*time.Millisecond:
		return errors.New("request deadline elapsed or invalid")
	case !slices.Contains(op.Modes, g.mode):
		return errors.New(protocol.WrongMode)
	case request.Expect.MissionDir != nil && *request.Expect.MissionDir != g.Eden.MissionDir,
		request.Expect.LoadSerial != nil && *request.Expect.LoadSerial != g.Eden.loadSerial,
		request.Expect.ChangeSerial != nil && *request.Expect.ChangeSerial != g.Eden.changeSerial,
		request.Expect.SaveCount != nil && *request.Expect.SaveCount != g.Eden.saves:
		return errors.New(protocol.StateChanged)
	}
	return nil
}

func (g *Game) reply(ticket string, v any) {
	body, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	if len(body) > transport.MaxBodyBytes {
		var tooLarge any
		message := "result exceeds the bridge frame limit"
		if reply, ok := v.(protocol.ExecReply); ok {
			reply.Outcome, reply.Message, reply.Value = protocol.ResultTooLarge, message, nil
			tooLarge = reply
		} else {
			var result protocol.Result
			if err := json.Unmarshal(body, &result); err != nil {
				panic(err)
			}
			result.Outcome, result.Message = protocol.ResultTooLarge, message
			tooLarge = result
		}
		body, err = json.Marshal(tooLarge)
		if err != nil {
			panic(err)
		}
	}
	quoted := `"` + strings.ReplaceAll(string(body), `"`, `""`) + `"`
	unquoted, ok := transport.UnquoteArgument(quoted)
	if !ok {
		panic("could not decode fake engine argument")
	}
	g.Extension.Call("reply", []string{ticket, unquoted}, g.OutputBytes)
}
