package cli_test

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/amterp/agentic-arma/internal/bridge/bridgetest"
	"github.com/amterp/agentic-arma/internal/bridge/client"
	"github.com/amterp/agentic-arma/internal/bridge/protocol"
	"github.com/amterp/agentic-arma/internal/bridge/transport"
	"github.com/amterp/agentic-arma/internal/cli"
	"github.com/amterp/agentic-arma/internal/game"
	"github.com/amterp/agentic-arma/internal/playthrough/format"
)

// watched is one run of playthrough watch beside a fake game, under the
// test's own clock.
type watched struct {
	t      *testing.T
	game   *bridgetest.Game
	dir    string
	deps   cli.Dependencies
	stdout bytes.Buffer
	stderr bytes.Buffer
	done   chan int
}

func newWatched(t *testing.T) *watched {
	local := t.TempDir()
	w := &watched{t: t, game: bridgetest.NewGame(), dir: format.StoreDir(local)}
	if err := os.MkdirAll(w.dir, 0o700); err != nil {
		t.Fatal(err)
	}
	w.game.Record(w.dir, time.Now)
	t.Cleanup(w.game.StopRecording)
	w.deps = cli.Dependencies{
		AppData: func() (string, error) { return local, nil },
		Bridge:  w.game.Client(),
		Clock: game.Clock{Now: time.Now, Sleep: func(ctx context.Context, d time.Duration) error {
			select {
			case <-time.After(d):
				return nil
			case <-ctx.Done():
				return ctx.Err()
			}
		}},
	}
	return w
}

// noGame makes every heartbeat find no game, and counts the tries.
func (w *watched) noGame() *int {
	dials := 0
	w.deps.Bridge.Dial = func(context.Context, uint32) (transport.Conn, uint32, error) {
		dials++
		return nil, 0, client.ErrUnavailable
	}
	return &dials
}

func (w *watched) start(args ...string) {
	w.command(append([]string{"playthrough", "watch"}, args...)...)
}

// command starts any aarma command beside the game.
func (w *watched) command(args ...string) {
	w.stdout.Reset()
	w.stderr.Reset()
	w.done = make(chan int, 1)
	go func() { w.done <- cli.Run(w.t.Context(), args, &w.stdout, &w.stderr, w.deps) }()
}

// finished lets a command run to its end and returns its exit code.
func (w *watched) finished() int {
	w.t.Helper()
	w.pass(time.Second)
	select {
	case code := <-w.done:
		return code
	default:
		w.t.Fatalf("the command is still running:\n%s%s", w.stdout.String(), w.stderr.String())
		return 0
	}
}

// pass lets time go by, the game running a frame every 50 ms.
func (w *watched) pass(d time.Duration) {
	const frame = 50 * time.Millisecond
	for ; d > 0; d -= frame {
		synctest.Wait()
		w.game.Clock.Advance(frame)
		w.game.Frame()
		time.Sleep(frame)
	}
	synctest.Wait()
}

type watchOutput struct {
	Watch    string `json:"watch"`
	Reason   string `json:"reason"`
	ID       string `json:"playthrough"`
	LastLine int    `json:"last_line"`
	Line     int    `json:"line"`
	Ending   *struct {
		State string `json:"state"`
	} `json:"ending"`
	Event struct {
		Kind       string `json:"kind"`
		Text       string `json:"text"`
		Label      string `json:"label"`
		Watched    *bool  `json:"watched"`
		Screenshot *struct {
			File string `json:"file"`
			Path string `json:"path"`
		} `json:"screenshot"`
	} `json:"untrusted_game_output"`
}

// lines is what the watch has printed so far.
func (w *watched) lines() []watchOutput {
	w.t.Helper()
	var out []watchOutput
	for _, text := range strings.Split(strings.TrimSpace(w.stdout.String()), "\n") {
		if text == "" {
			continue
		}
		var line watchOutput
		if err := json.Unmarshal([]byte(text), &line); err != nil {
			w.t.Fatalf("%q: %v", text, err)
		}
		out = append(out, line)
	}
	return out
}

// ended waits for the watch to end and returns its lines, the last of
// which says why.
func (w *watched) ended(reason string) []watchOutput {
	w.t.Helper()
	select {
	case code := <-w.done:
		lines := w.lines()
		if code != 0 || len(lines) == 0 || lines[len(lines)-1].Watch != "ended" || lines[len(lines)-1].Reason != reason {
			w.t.Fatalf("exit %d, want a watch ended by %s:\n%s%s", code, reason, w.stdout.String(), w.stderr.String())
		}
		return lines
	default:
		w.t.Fatalf("the watch is still running, want it ended by %s:\n%s%s", reason, w.stdout.String(), w.stderr.String())
		return nil
	}
}

func (w *watched) running() {
	w.t.Helper()
	select {
	case code := <-w.done:
		w.t.Fatalf("the watch ended with exit %d:\n%s%s", code, w.stdout.String(), w.stderr.String())
	default:
	}
}

// messages are the player's messages among the lines, each as
// "label watched text".
func messages(lines []watchOutput) []string {
	var out []string
	for _, line := range lines {
		if line.Event.Kind == "feedback" {
			watched := "unknown"
			if line.Event.Watched != nil {
				watched = map[bool]string{true: "watched", false: "unwatched"}[*line.Event.Watched]
			}
			out = append(out, line.Event.Label+" "+watched+" "+line.Event.Text)
		}
	}
	return out
}

func wantMessages(t *testing.T, lines []watchOutput, want ...string) {
	t.Helper()
	if got := messages(lines); strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("messages:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

func (w *watched) write(id string, lines ...string) {
	w.t.Helper()
	path := filepath.Join(w.dir, id+format.FileSuffix)
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0o600)
	if err != nil {
		w.t.Fatal(err)
	}
	defer file.Close()
	if _, err := file.WriteString(strings.Join(lines, "\n") + "\n"); err != nil {
		w.t.Fatal(err)
	}
}

const (
	watchOldID = "20261128T101500Z-aaaaaaaa"
	watchNewID = "20261129T161513Z-bbbbbbbb"
	watchOpen  = `{"n":0,"wall_unix_ms":1764324900000,"format":1,"pid":4242,"extension":"aarma test","generation":"game-1",` +
		`"e":{"k":"open","mission_name":"hold","world":"VR","in_preview":"true","player_id":"p1","utc":"2026-11-28T10:15:00.000Z"}}`
)

func watchKill(n int, simS string) string {
	return `{"n":` + strconv.Itoa(n) + `,"wall_unix_ms":1764324901000,"e":{"k":"kill","sim_s":"` + simS + `","killed_id":"u9","killer_id":"p1"}}`
}

func TestAnUnavailableBridgeWatchUsesTheLoneGamesRecording(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWatched(t)
		root := t.TempDir()
		process := startedProcess(root, bridgetest.PID)
		w.deps.Game = &fakeHost{games: []game.Process{*process}}
		w.noGame()
		w.start("--wait", "2s", "--kind", "kill")
		w.pass(500 * time.Millisecond)

		ownOpen := strings.Replace(watchOpen, `"pid":4242`, `"pid":`+strconv.FormatUint(uint64(process.PID), 10), 1)
		w.write(watchOldID, ownOpen, watchKill(1, "1"))
		w.write(watchNewID, watchOpen, watchKill(1, "1"))
		w.pass(time.Second)

		lines := w.ended("events")
		if lines[0].ID != watchOldID {
			t.Fatalf("the watch followed another PID's recording: %+v", lines)
		}
	})
}

// A game started beside another is always named by --pid, and its bridge can
// be busy just as a lone game's can.
func TestAnUnavailableBridgeWatchUsesTheNamedGamesRecording(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWatched(t)
		root := t.TempDir()
		named := startedProcess(root, bridgetest.PID)
		w.deps.Game = &fakeHost{games: []game.Process{*named}}
		w.noGame()
		w.start("--wait", "2s", "--kind", "kill", "--pid", strconv.FormatUint(uint64(named.PID), 10))
		w.pass(500 * time.Millisecond)

		namedOpen := strings.Replace(watchOpen, `"pid":4242`, `"pid":`+strconv.FormatUint(uint64(named.PID), 10), 1)
		w.write(watchOldID, namedOpen, watchKill(1, "1"))
		w.write(watchNewID, watchOpen, watchKill(1, "1"))
		w.pass(time.Second)

		lines := w.ended("events")
		if len(lines) == 0 || lines[0].ID != watchOldID {
			t.Fatalf("the watch did not follow the named game's recording: %+v", lines)
		}
	})
}

func TestAWatchStartedInTheEditorFollowsThePreviewToItsClose(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWatched(t)
		w.start()
		w.pass(time.Second)
		w.running()
		if printed := w.stdout.String(); printed != "" {
			t.Fatalf("printed with no recording to follow: %s", printed)
		}

		w.game.Enter(protocol.Preview)
		w.pass(6 * time.Second)
		lines := w.lines()
		if len(lines) == 0 || lines[0].Watch != "started" || lines[0].ID == "" {
			t.Fatalf("no started line:\n%s", w.stdout.String())
		}
		id := lines[0].ID
		file := id + "-1.png"
		path := filepath.Join(filepath.Dir(w.dir), "profile", "Users", "player", "Screenshots", "aarma", "feedback", file)
		writeFeedbackPNG(t, path)
		w.game.RecordFeedbackWithScreenshot("! send help to the north side", 1)
		w.game.RecordFeedback("the convoy took the wrong road")
		w.pass(time.Second)
		w.running()
		lines = w.lines()
		wantMessages(t, lines, "request watched ! send help to the north side", "note watched the convoy took the wrong road")
		found := false
		for _, line := range lines {
			if line.Event.Label == "request" {
				shot := line.Event.Screenshot
				if shot == nil || shot.File != file || shot.Path != path {
					t.Fatalf("want screenshot %s in the watched request:\n%s", path, w.stdout.String())
				}
				found = true
			}
		}
		if !found {
			t.Fatalf("no captured request:\n%s", w.stdout.String())
		}

		w.game.EndMission("ConvoySaved", false)
		w.pass(time.Second)
		lines = w.ended("mission_closed")
		last := lines[len(lines)-1]
		if last.Ending == nil || last.Ending.State != "win" || last.ID != lines[0].ID {
			t.Fatalf("ended line:\n%s", w.stdout.String())
		}
	})
}

func TestAPollReturnsWhatCameAfterItsLineAndWaitsNoLongerThanAsked(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWatched(t)
		w.game.Enter(protocol.Preview)
		w.pass(time.Second)
		w.game.RecordFeedback("an early note")

		w.start("--wait", "3s")
		w.pass(time.Second)
		first := w.ended("events")
		wantMessages(t, first, "note unwatched an early note")
		id, cursor := first[0].ID, first[len(first)-1].LastLine

		w.start("--wait", "3s", "--id", id, "--after-line", strconv.Itoa(cursor), "--requests")
		w.pass(2 * time.Second)
		w.running()
		w.pass(2 * time.Second)
		idle := w.ended("wait_elapsed")
		wantMessages(t, idle)
		if idle[len(idle)-1].Ending != nil {
			t.Fatalf("a running mission was given an ending:\n%s", w.stdout.String())
		}

		w.game.RecordFeedback("another note")
		w.game.RecordFeedback("! now")
		w.start("--wait", "3s", "--id", id, "--after-line", strconv.Itoa(idle[len(idle)-1].LastLine), "--requests")
		w.pass(time.Second)
		wantMessages(t, w.ended("events"), "request watched ! now")
	})
}

// Asking for other kinds as well must not drop the requests, nor leave the
// player told that nobody is watching.
func TestAWatchGivesRequestsBesideTheKindsAskedFor(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWatched(t)
		w.game.Enter(protocol.Preview)
		w.pass(time.Second)
		w.start("--wait", "3s", "--requests", "--kind", "kill")
		w.pass(time.Second)
		w.game.RecordFeedback("a note")
		w.game.RecordText(`{"k":"kill","sim_s":"2.000","killed_id":"u9","killer_id":"p1"}`)
		w.game.RecordFeedback("! send reinforcements")
		w.pass(time.Second)
		lines := w.ended("events")
		wantMessages(t, lines, "request watched ! send reinforcements")
		if !slices.ContainsFunc(lines, func(line watchOutput) bool { return line.Event.Kind == "kill" }) {
			t.Fatalf("the kill asked for was not given:\n%s", w.stdout.String())
		}
	})
}

func TestAWatchThatWouldNotPrintARequestNeverTellsTheGameAndOutlastsAPause(t *testing.T) {
	for _, args := range [][]string{{"--no-heartbeat"}, {"--kind", "kill"}} {
		synctest.Test(t, func(t *testing.T) {
			w := newWatched(t)
			w.game.Enter(protocol.Preview)
			w.pass(time.Second)
			w.start(args...)
			w.pass(time.Second)
			// A paused mission writes nothing, and the game still answers.
			w.game.Paused = true
			w.pass(15 * time.Second)
			w.running()
			w.game.Paused = false
			w.game.RecordFeedback("! is anyone there")
			w.game.EndMission("ConvoySaved", false)
			w.pass(time.Second)
			lines := w.ended("mission_closed")
			if w.game.Watched() {
				t.Fatal("the game was told that an agent is watching")
			}
			if args[0] == "--no-heartbeat" {
				wantMessages(t, lines, "request unwatched ! is anyone there")
			}
		})
	}
}

func TestWithNoGameAWatchFollowsARecordingThatBeginsAfterIt(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWatched(t)
		w.noGame()
		w.write(watchOldID, watchOpen)
		w.start()
		w.pass(time.Second)
		w.running()
		w.write(watchNewID, watchOpen, watchKill(1, "4.000"))
		w.pass(time.Second)
		w.write(watchNewID, `{"n":2,"wall_unix_ms":1764324902000,"e":{"k":"close","sim_s":"9.000"}}`)
		w.pass(time.Second)
		lines := w.ended("mission_closed")
		if lines[0].ID != watchNewID || len(lines) != 3 || lines[1].Event.Kind != "kill" || lines[1].Line != 2 {
			t.Fatalf("lines:\n%s", w.stdout.String())
		}
	})
}

func TestWithNoGameAWatchFollowsARecordingThatGrowsAndEndsWhenItStops(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWatched(t)
		w.noGame()
		w.write(watchOldID, watchOpen)
		w.start()
		w.pass(2 * time.Second)
		if printed := w.stdout.String(); printed != "" {
			t.Fatalf("followed a recording that did not grow: %s", printed)
		}
		w.write(watchOldID, watchKill(1, "4.000"))
		w.pass(9 * time.Second)
		w.running()
		w.pass(2 * time.Second)
		lines := w.ended("game_gone")
		if lines[0].ID != watchOldID || lines[1].Event.Kind != "kill" || lines[len(lines)-1].Ending.State != "none" {
			t.Fatalf("lines:\n%s", w.stdout.String())
		}
	})
}

func TestAFinishedRecordingIsPrintedAtOnceAndTheGameHearsNothing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWatched(t)
		dials := w.noGame()
		w.write(watchOldID, watchOpen, watchKill(1, "4.000"), `{"n":2,"wall_unix_ms":1764324902000,"e":{"k":"close","sim_s":"9.000"}}`)
		w.start("--id", watchOldID)
		synctest.Wait()
		if lines := w.ended("mission_closed"); len(lines) != 3 || *dials != 0 {
			t.Fatalf("%d dials, lines:\n%s", *dials, w.stdout.String())
		}
	})
}

func TestAWatchEndsWhenTheGameIsRecordingSomethingElse(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWatched(t)
		w.write(watchOldID, watchOpen, watchKill(1, "4.000"))
		w.game.Enter(protocol.Preview)
		w.pass(time.Second)
		w.start("--id", watchOldID)
		w.pass(time.Second)
		if lines := w.ended("recording_changed"); lines[1].Event.Kind != "kill" {
			t.Fatalf("lines:\n%s", w.stdout.String())
		}
		if w.game.Watched() {
			t.Fatal("a watch of an old recording told the game that an agent is watching")
		}
	})
}

func TestAWatchOfTheRecordingTheGameIsWritingTellsTheGame(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWatched(t)
		w.game.Enter(protocol.Preview)
		w.pass(time.Second)
		w.command("status")
		var status struct {
			RecordingID string `json:"recording_id"`
		}
		if code := w.finished(); code != 0 || json.Unmarshal(w.stdout.Bytes(), &status) != nil || status.RecordingID == "" {
			t.Fatalf("status: exit %d\n%s%s", code, w.stdout.String(), w.stderr.String())
		}
		if w.game.Watched() {
			t.Fatal("status told the game that an agent is watching")
		}
		w.start("--id", status.RecordingID, "--requests", "--wait", "2s")
		w.pass(3 * time.Second)
		w.ended("wait_elapsed")
		if !w.game.Watched() {
			t.Fatal("the watch did not tell the game")
		}
	})
}

func TestWatchRefusesACursorWithoutItsRecording(t *testing.T) {
	var stdout, stderr bytes.Buffer
	code := cli.Run(t.Context(), []string{"playthrough", "watch", "--after-line", "4"}, &stdout, &stderr, newWatched(t).deps)
	if code != 2 || stdout.Len() != 0 || !strings.Contains(stderr.String(), "--after-line needs --id") {
		t.Fatalf("exit %d: %s%s", code, stdout.String(), stderr.String())
	}
}
