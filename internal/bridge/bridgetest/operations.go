package bridgetest

import (
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/amterp/agentic-arma/internal/bridge/protocol"
	edenattributes "github.com/amterp/agentic-arma/internal/eden"
)

// Editor is the part of Eden the typed operations touch, modeled on what
// game version 2.22.154089 did.
type Editor struct {
	MissionName, World, MissionDir string
	ProfileName                    string
	// Entities holds each entity's attributes by Eden ID.
	Entities   map[int]map[string]protocol.Value
	edges      map[int]edenEntity
	links      []edenLink
	mission    map[string]protocol.Value
	nextID     int
	undoDelete func()
	// PlacePosition lets a test simulate an engine-adjusted position.
	PlacePosition func(protocol.Value) protocol.Value
	// OnSave stands for the engine writing the mission file.
	OnSave func()
	// OnScreenshot stands for the engine writing the image, and returns
	// what the engine's command returns. Nil accepts and writes nothing.
	OnScreenshot func(fileName string) bool
	// HoldClock keeps a new preview's mission clock at zero.
	HoldClock bool
	// PreviewFails makes the editor accept a preview and stay where it is.
	PreviewFails bool
	// LoseReplyTo names an operation that acts and whose reply is lost.
	LoseReplyTo string
	// LoseReplyTimes, when set, loses only that many replies to LoseReplyTo.
	LoseReplyTimes int
	// After runs once the named operation has acted and built its reply,
	// where another actor could change the game between a command's steps.
	After func(operation string)
	// MissionsDir is the profile's missions folder. The engine's loader
	// takes only `missions\<folder>` and opens that folder from here.
	MissionsDir string
	// OnPreview stands for the engine running the mission's scripts as a
	// preview starts.
	OnPreview func()
	// OnOpen stands for the engine reading the mission it loads.
	OnOpen func(missionDir string)
	// OpenStalls makes the editor accept an open and never load it.
	OpenStalls bool

	saves         int
	loadSerial    int
	changeSerial  int
	cleanSerial   int
	previewSerial int
	// ended is the last Ended event, which outlives its preview.
	ended ended
	// previewCandidate is the request the editor's last announcement of a
	// coming preview was made under, and previewOrigin the one the running
	// preview was. Both are empty for a start no request made.
	previewCandidate, previewOrigin string
	cancelNextPreview               bool
	previewCancelled                bool
	clockStarted                    bool
	fromEditor                      bool
}

// FixtureEntityID is the unit in the conformance fixture mission.
const FixtureEntityID = 1

func newEditor() Editor {
	eden := Editor{MissionName: "conformance", World: "vr", MissionDir: `c:\missions\conformance.vr\`, ProfileName: "player",
		Entities: make(map[int]map[string]protocol.Value), edges: make(map[int]edenEntity)}
	for i := range 4 {
		groupID := eden.add("group", "", -1, -1, protocol.Value{Kind: "nil"})
		// A man loaded from a mission file at y 4000 and on the ground reads
		// back like this in the game: the attribute is not the file's number.
		eden.add("object", "B_Soldier_F", groupID, -1, edenPosition(4000+float32(i)*25, 3999.95, -0.00143909454345703125))
	}
	eden.Entities[FixtureEntityID][edenattributes.Player] = protocol.Value{Kind: "b", Bool: true}
	eden.Entities[FixtureEntityID]["skill"] = protocol.Number(0.5)
	eden.Entities[FixtureEntityID]["rotation"] = edenPosition(0, 0, 0)
	return eden
}

// StartClock lets a preview held by HoldClock run.
func (g *Game) StartClock() { g.Eden.clockStarted = true }

func (g *Game) capabilities() []string {
	if g.Capabilities != nil {
		return g.Capabilities
	}
	var all []string
	for _, op := range protocol.Operations {
		all = append(all, op.Capability)
	}
	return all
}

func (g *Game) operation(name string) (protocol.Operation, bool) {
	for _, op := range protocol.Operations {
		if op.Name == name && op.Name != protocol.Status.Name {
			for _, capability := range g.capabilities() {
				if capability == op.Capability {
					return op, true
				}
			}
		}
	}
	return protocol.Operation{}, false
}

func (g *Game) operate(ticket, connection string, hello negotiation, op protocol.Operation, response protocol.Header, body []byte) {
	result := protocol.Result{Header: response, Outcome: protocol.Completed}
	reply := func(v any) {
		// Before the reply leaves, so the client always sees the event as
		// having happened by the time it reads the answer.
		if g.Eden.After != nil {
			g.Eden.After(op.Name)
		}
		if g.Eden.LoseReplyTo != op.Name {
			g.reply(ticket, v)
			return
		}
		if g.Eden.LoseReplyTimes > 0 {
			if g.Eden.LoseReplyTimes--; g.Eden.LoseReplyTimes == 0 {
				g.Eden.LoseReplyTo = ""
			}
		}
	}
	reject := func(message string) {
		g.reply(ticket, protocol.Result{Header: response, Outcome: protocol.Rejected, Message: message})
	}
	// Like the addon: admission first, on whatever the request carries,
	// then the operation's own arguments, then the claim.
	var action protocol.Action
	_ = json.Unmarshal(body, &action)
	if err := g.admit(hello, connection, action, op); err != nil {
		reject(err.Error())
		return
	}
	valid := func(checks ...bool) bool {
		if slices.Contains(checks, false) {
			reject(protocol.InvalidArguments)
			return false
		}
		_, claimed := g.Extension.Call("claim", []string{ticket}, g.OutputBytes)
		return claimed
	}
	eden := &g.Eden

	switch op.Name {
	case protocol.EdenMission.Name:
		if valid() {
			reply(protocol.EdenMissionReply{Result: result, MissionName: eden.MissionName, World: eden.World,
				MissionDir: eden.MissionDir, SaveCount: eden.saves})
		}
	case protocol.EdenState.Name:
		if valid() {
			reply(protocol.EdenStateReply{Result: result, MissionDir: eden.MissionDir, ProfileName: eden.ProfileName,
				SaveCount: eden.saves, LoadSerial: eden.loadSerial, ChangeSerial: eden.changeSerial, CleanSerial: eden.cleanSerial})
		}
	case protocol.EdenOpenMission.Name:
		var request protocol.EdenOpenMissionRequest
		if valid(json.Unmarshal(body, &request) == nil, request.Scenario != "") {
			folder, inMissions := strings.CutPrefix(request.Scenario, `missions\`)
			dir := filepath.Join(eden.MissionsDir, folder)
			_, err := os.Stat(filepath.Join(dir, "mission.sqm"))
			known := inMissions && eden.MissionsDir != "" && folder == filepath.Base(folder) && err == nil
			reply(protocol.EdenOpenMissionReply{Result: result, Accepted: known})
			// The engine loads after the script that asked has returned.
			if known && !eden.OpenStalls {
				g.Open(dir)
			}
		}
	case protocol.EdenSave.Name:
		if valid() {
			before := eden.saves
			eden.saves++
			eden.cleanSerial = eden.changeSerial
			if eden.OnSave != nil {
				eden.OnSave()
			}
			reply(protocol.EdenSaveReply{Result: result, SaveCountBefore: before, SaveCountAfter: eden.saves})
		}
	case protocol.EdenSetAttribute.Name:
		var request protocol.EdenSetAttributeRequest
		var fields map[string]json.RawMessage
		decoded := json.Unmarshal(body, &request)
		_ = json.Unmarshal(body, &fields)
		value, err := protocol.Received(fields["value"])
		_, hasID := fields["entity_id"]
		if valid(decoded == nil, err == nil, hasID, request.Attribute != "") {
			answer := protocol.EdenSetAttributeReply{Result: result, Received: value, Held: protocol.Value{Kind: "nil"}}
			if _, found := eden.Entities[request.EntityID]; found {
				// The engine reports success for every write, kept or not.
				answer.Found, answer.Accepted = true, true
				// An attribute change and the history step it makes.
				eden.changeSerial += 2
				answer.Held = eden.write(request.EntityID, request.Attribute, value)
			}
			reply(answer)
		}
	case protocol.Screenshot.Name:
		var request protocol.ScreenshotRequest
		if valid(json.Unmarshal(body, &request) == nil, request.FileName != "") {
			accepted := eden.OnScreenshot == nil || eden.OnScreenshot(request.FileName)
			reply(protocol.ScreenshotReply{Result: result, Accepted: accepted, ProfileName: eden.ProfileName})
		}
	case protocol.CameraScreenshot.Name:
		var request protocol.CameraScreenshotRequest
		if json.Unmarshal(body, &request) != nil {
			reject(protocol.InvalidArguments)
			return
		}
		position, positionOK := protocol.CameraPoint(request.CameraPositionASLM)
		aim, aimOK := protocol.CameraPoint(request.AimAtASLM)
		if !positionOK || !aimOK || position == aim || request.FileName == "" {
			reject(protocol.InvalidArguments)
			return
		}
		g.cameraShot = &cameraShot{
			ticket: ticket, fileName: request.FileName,
			deadline: hello.started.Add(time.Duration(request.RemainingMs) * time.Millisecond),
			reply: func(accepted bool, reason string) {
				result.Message = reason
				reply(protocol.ScreenshotReply{Result: result, Accepted: accepted, ProfileName: eden.ProfileName})
			},
			reject: reject,
		}
	case protocol.PreviewStart.Name:
		if valid() {
			reply(protocol.PreviewStartReply{Result: result, PreviewSerial: eden.previewSerial})
			// PreviewFails is a start the editor never announces; a
			// cancelled one is announced and then comes to nothing.
			switch {
			case eden.PreviewFails:
			case eden.cancelNextPreview:
				eden.cancelNextPreview, eden.previewCancelled, eden.previewCandidate = false, true, response.ID
			default:
				if eden.OnPreview != nil {
					eden.OnPreview()
				}
				g.enterPreview(response.ID)
			}
		}
	case protocol.PreviewOrigin.Name:
		if !eden.fromEditor {
			reject(protocol.NotEditorPreview)
		} else if valid() {
			reply(protocol.PreviewOriginReply{Result: result, PreviewSerial: eden.previewSerial, StartRequestID: eden.previewOrigin})
		}
	case protocol.MissionEnding.Name:
		if valid() {
			ending := protocol.MissionEndingReply{Result: result, PreviewSerial: eden.previewSerial,
				EndedSerial: eden.ended.serial, EndedRequestID: eden.ended.requestID, EndedEndType: eden.ended.endType,
				EndedTimeS: eden.ended.at, EndType: g.Mission.endType, Failed: g.Mission.failed,
				MissionTimeS: strconv.FormatFloat(g.Mission.Seconds, 'f', 3, 64)}
			reply(ending)
		}
	case protocol.Say.Name:
		var request protocol.SayRequest
		if valid(json.Unmarshal(body, &request) == nil, request.Validate() == nil) {
			said := g.say(request)
			said.Result = result
			reply(said)
		}
	case protocol.WatchAlive.Name:
		if valid() {
			reply(protocol.WatchAliveReply{Result: result, RecordingID: g.WatchAlive()})
		}
	case protocol.PreviewState.Name:
		if valid() {
			reply(protocol.PreviewStateReply{Result: result, PreviewSerial: eden.previewSerial,
				FromEditor: eden.fromEditor, ClockStarted: eden.clockStarted})
		}
	case protocol.MissionEnd.Name, protocol.DebriefingClose.Name:
		request := protocol.PreviewRequest{PreviewSerial: -1}
		_ = json.Unmarshal(body, &request)
		switch {
		case !eden.fromEditor:
			reject(protocol.NotEditorPreview)
		case request.PreviewSerial != eden.previewSerial:
			reject(protocol.WrongPreview)
		case !valid():
		case op.Name == protocol.DebriefingClose.Name:
			reply(result)
			g.Enter(protocol.Eden)
		default:
			deathScreen := eden.clockStarted && g.deathScreenOpen()
			reply(protocol.MissionEndReply{Result: result, Ended: eden.clockStarted, ClockStarted: eden.clockStarted,
				DeathScreenClosed: deathScreen})
			if eden.clockStarted {
				g.recordBridgeEnd(!deathScreen)
			}
			switch {
			case deathScreen:
				g.Enter(protocol.Eden)
			case eden.clockStarted:
				g.Enter(protocol.Debrief)
			}
		}
	case protocol.GameInfo.Name, protocol.ConfigClasses.Name, protocol.FunctionHeads.Name, protocol.MusicTracks.Name:
		g.operateKnowledge(op, body, result, valid, reply, reject)
	default:
		eden.operateScene(op, body, result, valid, reply, reject)
	}
}

// measuredRotation is what the engine held for an angle of 400 degrees.
// Its arithmetic is not known, so the fake repeats the measurement and
// wraps any other angle exactly.
const measuredRotation = "39.99998855590820312500"

// stored applies what the engine did to a value on the way in: a name that
// is not a string became empty, skill was held to 0..1, and a rotation's
// angles were wrapped into one turn.
func stored(attribute string, value protocol.Value) protocol.Value {
	switch {
	case attribute == "name" && value.Kind != "s":
		return protocol.Value{Kind: "s"}
	case attribute == "skill" && value.Kind == "n":
		return protocol.Number(float32(math.Min(1, math.Max(0, number(value)))))
	case attribute == "rotation" && value.Kind == "a":
		wrapped := protocol.Value{Kind: "a"}
		for _, angle := range value.Items {
			switch {
			case angle.Kind == "n" && number(angle) == 400:
				angle = protocol.Value{Kind: "n", Text: measuredRotation}
			case angle.Kind == "n":
				angle = protocol.Number(float32(math.Mod(math.Mod(number(angle), 360)+360, 360)))
			}
			wrapped.Items = append(wrapped.Items, angle)
		}
		return wrapped
	}
	return value
}

func number(value protocol.Value) float64 {
	parsed, _ := strconv.ParseFloat(value.Text, 64)
	return parsed
}

// SaveFromEditor is a save someone makes in the editor's own menu.
func (g *Game) SaveFromEditor() {
	g.Eden.saves++
	g.Eden.cleanSerial = g.Eden.changeSerial
	if g.Eden.OnSave != nil {
		g.Eden.OnSave()
	}
}

// Open is the editor loading the mission in a folder, dropping whatever it
// held: a new-mission event and a load event, as the game raised.
func (g *Game) Open(missionDir string) {
	g.Eden.MissionDir = missionDir
	g.Eden.loadSerial += 2
	g.Eden.previewCandidate = ""
	g.Eden.cleanSerial = g.Eden.changeSerial
	if g.Eden.OnOpen != nil {
		g.Eden.OnOpen(missionDir)
	}
	g.Enter(protocol.Eden)
	g.Enter(protocol.Eden)
}

// EditInEditor is a change someone makes by hand in the editor.
func (g *Game) EditInEditor() { g.Eden.changeSerial++ }

// State is the mode the game is in and how many saves it has completed.
func (g *Game) State() (protocol.Mode, string) {
	return g.mode, strconv.Itoa(g.Eden.saves)
}
