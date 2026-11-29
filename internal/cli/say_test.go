package cli_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"

	"github.com/amterp/agentic-arma/internal/bridge/bridgetest"
	"github.com/amterp/agentic-arma/internal/bridge/protocol"
	"github.com/amterp/agentic-arma/internal/playthrough"
	"github.com/amterp/agentic-arma/internal/playthrough/format"
)

func TestSaySpeaksAsAUnitOrAHeadquartersAndTheRecordingHoldsEachLineOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWatched(t)
		w.game.Units = map[string]bridgetest.Unit{
			"officer": {ID: "u2", Side: "WEST"},
			"gunner":  {ID: "u4", Side: "WEST", InVehicle: true},
			"enemy":   {ID: "u9", Side: "EAST"},
			"fallen":  {ID: "u3", Side: "WEST", Dead: true},
		}
		w.game.Enter(protocol.Preview)
		w.pass(0)

		for _, said := range [][]string{
			{"--as", "officer", "Move out."},
			{"--as", "u2", "--channel", "group", "On me."},
			{"--as", "gunner", "--channel", "vehicle", "Target ahead."},
			{"--as", "enemy", "--channel", "global", "You will not pass."},
			{"--as", "player", "--channel", "direct", "Psst.", "--sound", "line-1.ogg"},
			{"--hq", "WEST", "Crossroad to Alpha: a squad is on its way."},
			{"--hq", "EAST:PAPA_BEAR", "--channel", "command", "Hold the bridge."},
			{"--channel", "system", "The agent changed the weather."},
		} {
			w.command(append([]string{"say"}, said...)...)
			if code := w.finished(); code != 0 || !strings.Contains(w.stdout.String(), `"outcome":"said"`) {
				t.Fatalf("say %v: exit %d\n%s%s", said, code, w.stdout.String(), w.stderr.String())
			}
			if said[len(said)-2] == "--sound" && !strings.Contains(w.stdout.String(), `"file":"line-1.ogg","duration_s":1`) {
				t.Fatalf("say %v did not report its sound: %s", said, w.stdout.String())
			}
		}
		// The mission's own script saying what the bridge said earlier is
		// a line of its own.
		w.game.RecordEvent(format.Event{K: format.KindChat, SimS: "999.000", Channel: "1", UnitID: "u2", Text: "Move out.", Typed: "false"})

		for _, refused := range []struct {
			args []string
			code int
			want string
		}{
			{[]string{"--as", "nobody", "Hello."}, 1, "no unit in the running mission"},
			{[]string{"--as", "fallen", "Hello."}, 1, "that unit is dead"},
			{[]string{"--as", "officer", "--channel", "vehicle", "Hello."}, 1, "on foot"},
			{[]string{"--hq", "WEST:NOBODY", "Hello."}, 1, "holds that identity"},
			{[]string{"Hello."}, 2, "one speaker"},
			{[]string{"--hq", "NORTH", "Hello."}, 2, "not a side"},
			{[]string{"--hq", "WEST", "--channel", "group", "Hello."}, 2, "side and command channels only"},
			{[]string{"--as", "player", "--channel", "system", "Hello."}, 2, "no speaker"},
			{[]string{"--as", "player", "--sound", `..\\secret.ogg`, "Hello."}, 2, "not a sound file's name"},
			{[]string{"--as", "player", "--sound", "sounds/line.ogg", "Hello."}, 2, "not a sound file's name"},
			{[]string{"--as", "player", "--sound", "line.exe", "Hello."}, 2, "not a sound file's name"},
			{[]string{"--as", "player", "--sound", "\u212a.ogg", "Hello."}, 2, "not a sound file's name"},
			{[]string{"--as", "player", "--sound", "\u017fay.ogg", "Hello."}, 2, "not a sound file's name"},
			{[]string{"--as", "\u212aelvin", "Hello."}, 2, "not a variable's name"},
			{[]string{"--as", "player", "--sound", "CON.ogg", "Hello."}, 2, "a device"},
			{[]string{"--as", "player", "--sound", "nul.take-2.wav", "Hello."}, 2, "a device"},
			{[]string{"--as", "player", "--sound", "Lpt9.OGG", "Hello."}, 2, "a device"},
			{[]string{"--as", "player", ""}, 2, "the text is empty"},
			{[]string{"--as", "player", strings.Repeat("x", protocol.MaxSayTextChars+1)}, 2, "longer than"},
		} {
			w.command(append([]string{"say"}, refused.args...)...)
			if code := w.finished(); code != refused.code || !strings.Contains(w.stderr.String(), refused.want) || w.stdout.Len() != 0 {
				t.Fatalf("say %.60v: exit %d, want %d and %q\n%s%s", refused.args, code, refused.code, refused.want, w.stdout.String(), w.stderr.String())
			}
		}
		w.game.StopRecording()

		entries, err := os.ReadDir(w.dir)
		if err != nil || len(entries) != 1 {
			t.Fatalf("recordings: %v %v", entries, err)
		}
		file, err := os.Open(filepath.Join(w.dir, entries[0].Name()))
		if err != nil {
			t.Fatal(err)
		}
		defer file.Close()
		rec, err := playthrough.Read(file)
		if err != nil || !rec.Problems.None() {
			t.Fatalf("recording: %v %+v", err, rec.Problems)
		}
		var got []string
		for _, event := range playthrough.Build(rec).Events {
			switch event.Kind {
			case string(playthrough.KindSay):
				got = append(got, strings.TrimSpace("say "+event.Channel+" "+event.From+" "+strings.Fields(event.Unit + " -")[0]+" "+event.Sound+": "+event.Text))
			case string(playthrough.KindChat):
				got = append(got, "chat "+event.Channel+": "+event.Text)
			}
		}
		want := []string{
			"say side  unknown : Move out.",
			"say group  unknown : On me.",
			"say vehicle  unknown : Target ahead.",
			"say global  unknown : You will not pass.",
			"say direct  player line-1.ogg: Psst.",
			"say side WEST HQ - : Crossroad to Alpha: a squad is on its way.",
			"say command EAST PAPA_BEAR - : Hold the bridge.",
			"say system  - : The agent changed the weather.",
			"chat 1: Move out.",
		}
		if strings.Join(got, "\n") != strings.Join(want, "\n") {
			t.Fatalf("recorded:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
		}
	})
}

func TestSayIsRefusedOutsideAMission(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWatched(t)
		w.command("say", "--as", "player", "Hello.")
		if code := w.finished(); code != 1 || !strings.Contains(w.stderr.String(), protocol.WrongMode) {
			t.Fatalf("exit %d\n%s%s", code, w.stdout.String(), w.stderr.String())
		}
	})
}
