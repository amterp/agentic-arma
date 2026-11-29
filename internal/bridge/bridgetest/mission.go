package bridgetest

import (
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/amterp/agentic-arma/internal/bridge/protocol"
	"github.com/amterp/agentic-arma/internal/playthrough/format"
)

// Mission is the running mission's clock. In a preview whose clock has
// started, mission time advances with the game's clock times the
// acceleration, and stands still while the game is paused or draws no frames.
type Mission struct {
	Seconds      float64
	Acceleration float64
	// HoldAcceleration makes the mission ignore setAccTime.
	HoldAcceleration bool

	// LoseClockReads is how many of the next clock reads lose their reply.
	LoseClockReads int

	// NoDebriefing is a mission whose description.ext switches the
	// debriefing off: a completed mission goes straight to the editor.
	NoDebriefing bool

	playerDiedAtSeconds *float64
	tickedAt            time.Time
	// endType and failed are what the engine's missionEnd command reports:
	// nothing until the mission ends or the player dies.
	endType string
	failed  bool
	// pendingEnd is an ending BIS_fnc_endMission has been asked for.
	pendingEnd *pendingEnd
}

type pendingEnd struct {
	atSeconds float64
	name      string
	failed    bool
}

// ended is the engine's Ended event as the addon keeps it.
type ended struct {
	serial                 int
	requestID, endType, at string
}

// endMissionDelaySeconds is how long BIS_fnc_endMission takes to end the
// mission: 13.07 seconds for a win and 13.10 for a loss in game 2.22.
const endMissionDelaySeconds = 13.07

// EndMission ends the running mission as the engine does. A completed
// mission raises the Ended event and goes to its debriefing. A failed one
// raises no event and stays in the mission, on the mission-failed screen,
// with its clock stopped unless the player had died.
func (g *Game) EndMission(name string, failed bool) {
	if g.mode != protocol.Preview || g.Mission.failed {
		return
	}
	g.Mission.pendingEnd = nil
	g.Mission.endType, g.Mission.failed = name, failed
	if failed {
		g.recordMissionEnd()
		return
	}
	g.Eden.ended = ended{g.Eden.previewSerial, g.Eden.previewOrigin, name, strconv.FormatFloat(g.Mission.Seconds, 'f', 3, 64)}
	g.RecordEvent(format.Event{K: format.KindEnded, SimS: simS(g.Mission.Seconds), Ending: name})
	g.recordMissionEnd()
	if g.Mission.NoDebriefing {
		g.enter(protocol.Eden)
		return
	}
	g.enter(protocol.Debrief)
}

// KillPlayer is the player's death, which does not end the mission.
func (g *Game) KillPlayer() {
	if g.Mission.playerDiedAtSeconds != nil {
		return
	}
	died := g.Mission.Seconds
	g.Mission.playerDiedAtSeconds = &died
	g.RecordEvent(format.Event{K: format.KindKill, SimS: simS(died), KilledID: PlayerEntityID})
	if g.Mission.endType == "" {
		g.Mission.endType = format.KilledEndType
		g.recordMissionEnd()
	}
}

// deathScreenDelaySeconds is how long after the player's death the game
// opens its death screen: closed at 3.51 seconds and open at 3.65 in game
// 2.22.
const deathScreenDelaySeconds = 3.6

func (g *Game) startMission() {
	g.Mission.Seconds, g.Mission.Acceleration, g.Mission.tickedAt = 0, 1, g.Clock.Now()
	g.Mission.playerDiedAtSeconds, g.Mission.pendingEnd = nil, nil
	g.Mission.endType, g.Mission.failed = "", false
}

// deathScreenOpen reports whether the game shows its mission-failed screen,
// which follows the player's death or a failed mission and holds the
// mission open against an ending.
func (g *Game) deathScreenOpen() bool {
	died := g.Mission.playerDiedAtSeconds
	return g.mode == protocol.Preview && (g.Mission.failed || died != nil && g.Mission.Seconds-*died >= deathScreenDelaySeconds)
}

// missionStopped reports whether a failed mission holds its clock, which it
// does unless the player had died.
func (g *Game) missionStopped() bool {
	return g.mode == protocol.Preview && g.Mission.failed && g.Mission.playerDiedAtSeconds == nil
}

func (g *Game) tickMission() {
	now := g.Clock.Now()
	running := (g.mode == protocol.Preview || g.mode == protocol.SinglePlay) && g.Eden.clockStarted
	if running && !g.Paused && !g.FramesStopped && !g.missionStopped() {
		g.Mission.Seconds += now.Sub(g.Mission.tickedAt).Seconds() * g.Mission.Acceleration
	}
	g.Mission.tickedAt = now
	g.recordPlayerSample()
	if pending := g.Mission.pendingEnd; pending != nil && running && g.Mission.Seconds >= pending.atSeconds {
		// The mission ends at the moment the function chose, not at the
		// frame that noticed.
		if !g.missionStopped() {
			g.Mission.Seconds = pending.atSeconds
		}
		g.EndMission(pending.name, pending.failed)
	}
}

var (
	endingScript   = regexp.MustCompile(`^(endMission|failMission) "([A-Za-z0-9_]+)"; nil$`)
	endingFunction = regexp.MustCompile(`^\["([A-Za-z0-9_]+)", (true|false)\] spawn BIS_fnc_endMission; nil$`)
)

// missionAnswer answers the scripts that read and set the mission clock.
func (g *Game) missionAnswer(script string) (Result, bool) {
	if g.mode != protocol.Preview && g.mode != protocol.SinglePlay {
		return Result{}, false
	}
	scalar := func(value float64) (Result, bool) {
		// The engine prints a number with six significant digits.
		text := strconv.FormatFloat(value, 'g', 6, 64)
		return Result{Type: "SCALAR", Value: &text}, true
	}
	truth := func(value bool) (Result, bool) {
		text := strconv.FormatBool(value)
		return Result{Type: "BOOL", Value: &text}, true
	}
	if match := endingScript.FindStringSubmatch(script); match != nil && g.mode == protocol.Preview {
		g.EndMission(match[2], match[1] == "failMission")
		return Result{Type: "nil"}, true
	}
	if match := endingFunction.FindStringSubmatch(script); match != nil && g.mode == protocol.Preview {
		if g.Mission.pendingEnd == nil {
			g.Mission.pendingEnd = &pendingEnd{g.Mission.Seconds + endMissionDelaySeconds, match[1], match[2] == "false"}
		}
		return Result{Type: "nil"}, true
	}
	switch {
	case script == "player setDamage 1":
		g.KillPlayer()
		return Result{Type: "nil"}, true
	case script == "alive player":
		return truth(g.Mission.playerDiedAtSeconds == nil)
	case script == "!isNull findDisplay 58":
		return truth(g.deathScreenOpen())
	case script == "time toFixed 3" && g.Mission.LoseClockReads > 0:
		g.Mission.LoseClockReads--
		return Result{LoseReply: true}, true
	case script == "time toFixed 3":
		text := strconv.Quote(strconv.FormatFloat(g.Mission.Seconds, 'f', 3, 64))
		return Result{Type: "STRING", Value: &text}, true
	case script == "accTime":
		return scalar(g.Mission.Acceleration)
	case script == "typeName (time toFixed 3)":
		text := `"STRING"`
		return Result{Type: "STRING", Value: &text}, true
	case script == "setAccTime 2; private _held = accTime; setAccTime 1; _held":
		return scalar(2)
	case strings.HasPrefix(script, "setAccTime "):
		asked, err := strconv.ParseFloat(strings.TrimPrefix(script, "setAccTime "), 64)
		if err != nil {
			return Result{}, false
		}
		if !g.Mission.HoldAcceleration {
			g.Mission.Acceleration = asked
		}
		return Result{Type: "nil"}, true
	}
	return Result{}, false
}
