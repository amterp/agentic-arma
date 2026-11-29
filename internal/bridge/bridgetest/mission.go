package bridgetest

import (
	"strconv"
	"strings"
	"time"

	"github.com/amterp/agentic-arma/internal/bridge/protocol"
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

	playerDiedAtSeconds *float64
	tickedAt            time.Time
}

// deathScreenDelaySeconds is how long after the player's death the game
// opens its death screen: closed at 3.51 seconds and open at 3.65 in game
// 2.22.
const deathScreenDelaySeconds = 3.6

func (g *Game) startMission() {
	g.Mission.Seconds, g.Mission.Acceleration, g.Mission.tickedAt = 0, 1, g.Clock.Now()
	g.Mission.playerDiedAtSeconds = nil
}

// deathScreenOpen reports whether the game shows the screen that follows
// the player's death, which holds the mission open against an ending.
func (g *Game) deathScreenOpen() bool {
	died := g.Mission.playerDiedAtSeconds
	return g.mode == protocol.Preview && died != nil && g.Mission.Seconds-*died >= deathScreenDelaySeconds
}

func (g *Game) tickMission() {
	now := g.Clock.Now()
	running := (g.mode == protocol.Preview || g.mode == protocol.SinglePlay) && g.Eden.clockStarted
	if running && !g.Paused && !g.FramesStopped {
		g.Mission.Seconds += now.Sub(g.Mission.tickedAt).Seconds() * g.Mission.Acceleration
	}
	g.Mission.tickedAt = now
}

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
	switch {
	case script == "player setDamage 1":
		if g.Mission.playerDiedAtSeconds == nil {
			died := g.Mission.Seconds
			g.Mission.playerDiedAtSeconds = &died
		}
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
