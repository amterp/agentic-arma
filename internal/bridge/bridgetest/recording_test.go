package bridgetest_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/amterp/agentic-arma/internal/bridge/bridgetest"
	"github.com/amterp/agentic-arma/internal/bridge/protocol"
	"github.com/amterp/agentic-arma/internal/playthrough"
)

type recordedGame struct {
	*bridgetest.Game
	t   *testing.T
	dir string
	now time.Time
}

func newRecordedGame(t *testing.T) *recordedGame {
	g := &recordedGame{Game: bridgetest.NewGame(), t: t, dir: filepath.Join(t.TempDir(), "playthroughs"),
		now: time.Date(2026, 11, 29, 16, 15, 13, 0, time.UTC)}
	g.Record(g.dir, func() time.Time { return g.now })
	t.Cleanup(g.StopRecording)
	return g
}

func (g *recordedGame) run(seconds int) {
	// An eighth of a second adds up exactly, so a sample falls on each second.
	for range seconds * 8 {
		g.Clock.Advance(125 * time.Millisecond)
		g.now = g.now.Add(125 * time.Millisecond)
		g.Frame()
	}
}

// recordings reads every recording, oldest first, and says what each holds.
func (g *recordedGame) recordings() []string {
	g.t.Helper()
	files, _ := os.ReadDir(g.dir)
	var out []string
	for _, file := range files {
		data, err := os.Open(filepath.Join(g.dir, file.Name()))
		if err != nil {
			g.t.Fatal(err)
		}
		rec, err := playthrough.Read(data)
		data.Close()
		if err != nil {
			g.t.Fatalf("%s: %v", file.Name(), err)
		}
		if !rec.Problems.None() {
			g.t.Fatalf("%s: %+v", file.Name(), rec.Problems)
		}
		timeline := playthrough.Build(rec)
		kinds := []string{playthrough.Origin(rec.Open), "request=" + rec.Open.PreviewRequestID, "unsaved=" + rec.Open.EditorUnsaved}
		for _, event := range timeline.Events {
			kinds = append(kinds, event.Kind)
		}
		kinds = append(kinds, "ending="+timeline.Ending.State+" "+timeline.Ending.Name)
		if timeline.Closed {
			kinds = append(kinds, "closed")
		}
		out = append(out, strings.Join(kinds, ", "))
	}
	return out
}

func (g *recordedGame) want(want ...string) {
	g.t.Helper()
	got := g.recordings()
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		g.t.Fatalf("recordings:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

func TestAGameRecordsNothingUnlessAsked(t *testing.T) {
	game := bridgetest.NewGame()
	game.Enter(protocol.Preview)
	game.RecordFeedback("nobody is listening")
	game.EndMission("End1", false)
}

func TestTheEditorAloneRecordsNothing(t *testing.T) {
	g := newRecordedGame(t)
	g.run(3)
	g.want()
}

func TestAPreviewIsRecordedFromItsStartToItsEnding(t *testing.T) {
	g := newRecordedGame(t)
	g.EditInEditor()
	g.Enter(protocol.Preview)
	g.run(2)
	g.RecordFeedback("the convoy never moved")
	g.EndMission("ConvoySaved", false)
	g.want("manual_preview, request=, unsaved=true, feedback, ended, mission_end, ending=win ConvoySaved, closed")
	rec := g.recordings()
	g.RecordFeedback("after the mission")
	g.run(2)
	if again := g.recordings(); strings.Join(again, "\n") != strings.Join(rec, "\n") {
		t.Fatalf("a closed recording grew: %v", again)
	}
}

func TestADeathThenAFailureIsALossAndTheRecordingStaysOpen(t *testing.T) {
	g := newRecordedGame(t)
	g.Enter(protocol.Preview)
	g.run(1)
	g.KillPlayer()
	g.run(4)
	g.EndMission("PlayerDied", true)
	g.want("manual_preview, request=, unsaved=false, kill, mission_end, player_damaged, mission_end, ending=loss PlayerDied")
	g.Enter(protocol.Eden)
	g.want("manual_preview, request=, unsaved=false, kill, mission_end, player_damaged, mission_end, ending=loss PlayerDied, closed")
}

func TestEachMissionGetsItsOwnRecording(t *testing.T) {
	g := newRecordedGame(t)
	g.Enter(protocol.Preview)
	g.run(1)
	g.Enter(protocol.Preview)
	g.run(1)
	g.Enter(protocol.Eden)
	g.Enter(protocol.SinglePlay)
	g.want(
		"manual_preview, request=, unsaved=false, ending=none , closed",
		"manual_preview, request=, unsaved=false, ending=none , closed",
		"played, request=, unsaved=, ending=none ",
	)
}

func TestAPlayerSampleIsWrittenEveryMissionSecondAndNoneWhilePaused(t *testing.T) {
	g := newRecordedGame(t)
	g.Enter(protocol.Preview)
	g.run(3)
	g.Paused = true
	g.run(5)
	g.Paused = false
	g.run(1)
	files, _ := os.ReadDir(g.dir)
	data, _ := os.ReadFile(filepath.Join(g.dir, files[0].Name()))
	var times []string
	for line := range strings.Lines(string(data)) {
		if strings.Contains(line, `"k":"player"`) {
			_, after, _ := strings.Cut(line, `"sim_s":"`)
			times = append(times, after[:5])
		}
	}
	if got := strings.Join(times, " "); got != "0.125 1.000 2.000 3.000 4.000" {
		t.Fatalf("player samples at %s", got)
	}
}
