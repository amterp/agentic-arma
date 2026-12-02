package bridgetest

import (
	"encoding/json"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/amterp/agentic-arma/internal/bridge/protocol"
	"github.com/amterp/agentic-arma/internal/playthrough/format"
	"github.com/amterp/agentic-arma/internal/playthrough/recorder"
)

// PlayerEntityID is the player's ID in the fake's recordings.
const PlayerEntityID = "fakePlayer1"

type playthroughRecording struct {
	recorder *recorder.Recorder
	now      func() time.Time
	names    int
	open     bool
	// id is the open recording's ID, as rec_open answers the addon.
	id string
	// watchedUntil is when the last watch_alive request stops counting.
	watchedUntil time.Time
	// playerDueS is the mission time of the next player sample.
	playerDueS float64
}

type recordingDir string

func (d recordingDir) MakeDir() error { return os.MkdirAll(string(d), 0o700) }

func (d recordingDir) List() ([]recorder.File, error) {
	entries, err := os.ReadDir(string(d))
	if err != nil {
		return nil, err
	}
	var files []recorder.File
	for _, entry := range entries {
		if info, err := entry.Info(); err == nil {
			files = append(files, recorder.File{Name: entry.Name(), SizeBytes: info.Size()})
		}
	}
	return files, nil
}

func (d recordingDir) CreateNew(name string) (io.WriteCloser, error) {
	return os.OpenFile(filepath.Join(string(d), name), os.O_WRONLY|os.O_CREATE|os.O_EXCL|os.O_APPEND, 0o600)
}

// Record makes the fake record every mission it runs into dir, with the
// extension's real writer, as the addon does in the game. now is the
// extension's wall clock. The writer runs without its goroutine, so a test
// that uses a fake clock stays in control of every step.
func (g *Game) Record(dir string, now func() time.Time) {
	g.playthrough.now = now
	g.playthrough.recorder = recorder.New(recorder.Config{
		FS:  recordingDir(dir),
		Now: now,
		RandomName: func() string {
			const alphabet = "abcdefghijklmnopqrstuvwxyz234567"
			g.playthrough.names++
			name, rest := make([]byte, 8), g.playthrough.names
			for i := len(name) - 1; i >= 0; i-- {
				name[i] = alphabet[rest%32]
				rest /= 32
			}
			return string(name)
		},
	})
}

func simS(seconds float64) string { return strconv.FormatFloat(seconds, 'f', 3, 64) }

// openRecording is the addon's recorder seeing the first frame of a mission.
func (g *Game) openRecording() {
	if g.playthrough.recorder == nil {
		return
	}
	open := format.Event{K: format.KindOpen, MissionName: g.Eden.MissionName, BriefingName: g.Eden.MissionName,
		World: g.Eden.World, MissionDir: g.Eden.MissionDir, InPreview: "false", PlayerID: PlayerEntityID,
		GameVersion: "2.22", UTC: g.playthrough.now().UTC().Format("2006-01-02T15:04:05.000Z")}
	if g.mode == protocol.Preview {
		open.InPreview = "true"
		open.PreviewSerial = strconv.Itoa(g.Eden.previewSerial)
		open.PreviewRequestID = g.Eden.previewOrigin
		open.EditorUnsaved = strconv.FormatBool(g.Eden.changeSerial != g.Eden.cleanSerial)
	}
	header := recorder.Header{PID: PID, Extension: "aarma fake", Generation: g.generation.Process}
	id, err := g.playthrough.recorder.Open(header, strconv.Itoa(format.FormatVersion), eventText(open))
	if err != nil {
		return
	}
	g.playthrough.open, g.playthrough.id, g.playthrough.playerDueS = true, id, 0
	g.RecordEvent(format.Event{K: format.KindEntity, ID: PlayerEntityID, EntityKind: format.EntityUnit,
		Class: "B_Soldier_F", Name: g.Eden.ProfileName, Side: "WEST"})
}

// StopRecording closes the recording a running mission holds open, as the
// game exiting does. Windows does not let a test remove a file that is
// still open.
func (g *Game) StopRecording() { g.closeRecording() }

func (g *Game) closeRecording() {
	if !g.playthrough.open {
		return
	}
	g.RecordEvent(format.Event{K: format.KindClose, SimS: simS(g.Mission.Seconds)})
	g.playthrough.recorder.Close()
	g.playthrough.open, g.playthrough.id = false, ""
}

// RecordEvent appends an event to the open recording, as a handler of the
// addon's recorder would. It does nothing while no mission is recorded.
func (g *Game) RecordEvent(event format.Event) {
	g.RecordText(eventText(event))
}

// RecordText appends text as the event, checked only as the extension checks
// it, for what a mission's own script could send.
func (g *Game) RecordText(event string) {
	if g.playthrough.open {
		g.playthrough.recorder.Append(strconv.Itoa(format.FormatVersion), event)
	}
}

// RecordFeedback is the player submitting the addon's message box: the
// event, and the line shown back, which the game's chat handler records too.
func (g *Game) RecordFeedback(text string) {
	g.recordFeedback(text, "")
}

func (g *Game) RecordFeedbackWithScreenshot(text string, sequence uint32) {
	g.recordFeedback(text, strconv.FormatUint(uint64(sequence), 10))
}

func (g *Game) recordFeedback(text, screenshotSeq string) {
	watched := g.Watched()
	g.RecordEvent(format.Event{K: format.KindFeedback, SimS: simS(g.Mission.Seconds), Text: text, Watched: strconv.FormatBool(watched),
		ScreenshotSeq: format.ScreenshotSequence(screenshotSeq)})
	echo := format.EchoNote
	if strings.HasPrefix(strings.TrimLeft(text, " \t"), format.RequestPrefix) {
		echo = format.EchoRequestUnwatched
		if watched {
			echo = format.EchoRequestSent
		}
	}
	seconds := int(g.Mission.Seconds)
	g.RecordEvent(format.Event{K: format.KindChat, SimS: simS(g.Mission.Seconds), Channel: format.SystemChannel, Typed: "false",
		Text: fmt.Sprintf("[%d:%02d] %s%s", seconds/60, seconds%60, echo, text)})
}

// Unit is someone in the fake's mission who can be made to speak.
type Unit struct {
	ID   string
	Side string
	Dead bool
	// InVehicle is whether the unit has a vehicle channel to speak on.
	InVehicle bool
}

// hqIdentities are the headquarters identities the fake's config holds.
var hqIdentities = []string{protocol.SayDefaultIdentity, "PAPA_BEAR"}

// say is the addon's say handler: it records the line, and the chat
// handler then records the same line again when the engine shows it, which
// it does for a unit on the player's side and for the system channel.
func (g *Game) say(request protocol.SayRequest) protocol.SayReply {
	var reply protocol.SayReply
	var unit *Unit
	if request.Speaker != "" {
		units := map[string]Unit{protocol.SayPlayer: {ID: PlayerEntityID, Side: "WEST"}}
		for name, unit := range g.Units {
			units[name], units[unit.ID] = unit, unit
		}
		found, known := units[request.Speaker]
		switch {
		case !known:
			reply.Problem = protocol.SayNoUnit
		case found.Dead:
			reply.Problem = protocol.SayUnitDead
		case request.Channel == protocol.SayVehicle && !found.InVehicle:
			reply.Problem = protocol.SayUnitOnFoot
		}
		unit = &found
	}
	if request.HQSide != "" && !slices.Contains(hqIdentities, request.HQIdentity) {
		reply.Problem = protocol.SayNoIdentity
	}
	if reply.Problem != "" {
		return reply
	}
	said := format.Event{K: format.KindSay, SimS: simS(g.Mission.Seconds), Channel: request.Channel, Text: request.Text,
		Side: request.HQSide, Identity: request.HQIdentity, Sound: request.Sound}
	if unit != nil {
		said.UnitID = unit.ID
	}
	g.RecordEvent(said)
	// The player is shown the system and global channels whoever speaks,
	// and the side, command and group channels of a unit on their side.
	shown := request.Channel == protocol.SaySystem || request.Channel == protocol.SayGlobal ||
		(unit != nil && unit.Side == "WEST" && request.Channel != protocol.SayDirect && request.Channel != protocol.SayVehicle)
	if shown {
		g.RecordEvent(format.Event{K: format.KindChat, SimS: simS(g.Mission.Seconds), Channel: format.ChatChannelOf[request.Channel],
			UnitID: said.UnitID, Text: request.Text, Typed: "false"})
	}
	if request.Sound != "" {
		reply.SoundDurationS = 1
	}
	return reply
}

// Watched is whether the addon counts an agent as watching.
func (g *Game) Watched() bool { return g.Clock.Now().Before(g.playthrough.watchedUntil) }

// WatchAlive is the addon taking a watching agent's heartbeat. It returns
// the ID of the open recording, or none.
func (g *Game) WatchAlive() string {
	g.playthrough.watchedUntil = g.Clock.Now().Add(protocol.WatchAliveSeconds * time.Second)
	return g.playthrough.id
}

func (g *Game) recordPlayerSample() {
	if !g.playthrough.open || g.Mission.Seconds < g.playthrough.playerDueS {
		return
	}
	damage := "0.00"
	if g.Mission.playerDiedAtSeconds != nil {
		damage = "1.00"
	}
	g.RecordEvent(format.Event{K: format.KindPlayer, SimS: simS(g.Mission.Seconds),
		PosASL: []string{"4000.00", "3999.95", "5.00"}, Dir: "0", Damage: damage,
		AccTime: strconv.FormatFloat(g.Mission.Acceleration, 'g', -1, 64), FPS: "60"})
	g.playthrough.playerDueS = math.Floor(g.Mission.Seconds) + format.PlayerPeriodS
}

// recordBridgeEnd writes what the game records when the bridge ends the
// mission: the addon's own line, then the Ended event the engine raises for
// endMission. With the death screen open the bridge closes that screen
// instead, and no Ended event follows.
func (g *Game) recordBridgeEnd(raisesEnded bool) {
	g.RecordEvent(format.Event{K: format.KindBridgeEnd, SimS: simS(g.Mission.Seconds)})
	if raisesEnded {
		g.RecordEvent(format.Event{K: format.KindEnded, SimS: simS(g.Mission.Seconds), Ending: "END1"})
	}
}

func (g *Game) recordMissionEnd() {
	g.RecordEvent(format.Event{K: format.KindMissionEnd, SimS: simS(g.Mission.Seconds),
		Ending: g.Mission.endType, Failed: strconv.FormatBool(g.Mission.failed)})
}

func eventText(event format.Event) string {
	text, err := json.Marshal(event)
	if err != nil {
		panic(err)
	}
	return string(text)
}
