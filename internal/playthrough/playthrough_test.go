package playthrough_test

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"testing"

	"github.com/amterp/agentic-arma/internal/playthrough"
	snap "github.com/amterp/go-snap"
)

// A case gives a recording either as EVENTS, one event per line, which the
// test frames as the extension would, or as RAW, the file's own text, for
// cases about the frame. FOLLOW also reads the recording as a watch would,
// a few bytes at a time, and FOLLOWED shows what it gives, each event after
// the number of the file line that produced it. FOLLOW holds the watch's
// options as JSON; {} asks for everything.
func TestRecordings(t *testing.T) {
	suite := snap.Suite{
		Inputs:  []snap.Input{{Name: "EVENTS", List: true}, {Name: "RAW"}, {Name: "FOLLOW"}},
		Outputs: []snap.Output{{Name: "TIMELINE"}, {Name: "FOLLOWED"}, {Name: "ENDING"}, {Name: "PROBLEMS"}, {Name: "ERROR"}},
		Run: func(t *testing.T, c *snap.Case) {
			text := c.Text("RAW")
			if c.Has("EVENTS") {
				text = frame(t, c.List("EVENTS"))
			}
			rec, err := playthrough.Read(strings.NewReader(text))
			if err != nil {
				c.Out("ERROR", err.Error())
				return
			}
			timeline := playthrough.Build(rec)
			var lines []string
			for _, event := range timeline.Events {
				lines = append(lines, compact(t, event))
			}
			c.Out("TIMELINE", strings.Join(lines, "\n"))
			if c.Has("FOLLOW") {
				c.Out("FOLLOWED", strings.Join(follow(t, text, c.Text("FOLLOW")), "\n"))
			}
			c.Out("ENDING", compact(t, timeline.Ending))
			if !rec.Problems.None() {
				c.Out("PROBLEMS", compact(t, rec.Problems))
			}
		},
	}
	snap.Run(t, "testdata", &suite)
}

// follow feeds a recording to a watch seven bytes at a time, so every line
// arrives in pieces.
func follow(t *testing.T, text, optionsJSON string) []string {
	t.Helper()
	var options playthrough.WatchOptions
	if err := json.Unmarshal([]byte(optionsJSON), &options); err != nil {
		t.Fatalf("FOLLOW: %v", err)
	}
	var tail playthrough.Tail
	var watcher *playthrough.Watcher
	var followed []string
	for len(text) > 0 {
		piece := text[:min(7, len(text))]
		text = text[len(piece):]
		records, err := tail.Feed([]byte(piece))
		if err != nil {
			t.Fatal(err)
		}
		if watcher == nil && tail.Started() {
			watcher = playthrough.NewWatcher(tail.Recording().Header, tail.Recording().Open, options)
		}
		for _, record := range records {
			for _, event := range watcher.Add(record) {
				followed = append(followed, fmt.Sprintf("%d %s", event.FileLine, compact(t, event)))
			}
		}
	}
	return followed
}

const startWallMs = 1764432913000

func frame(t *testing.T, events []string) string {
	t.Helper()
	var out strings.Builder
	for n, event := range events {
		var fields struct {
			SimS string `json:"sim_s"`
		}
		if err := json.Unmarshal([]byte(event), &fields); err != nil {
			t.Fatalf("event %d: %v", n, err)
		}
		seconds, _ := strconv.ParseFloat(fields.SimS, 64)
		header := ""
		if n == 0 {
			header = `"format":1,"pid":4242,"extension":"aarma test","generation":"game-1",`
		}
		fmt.Fprintf(&out, `{"n":%d,"wall_unix_ms":%d,%s"e":%s}`+"\n", n, startWallMs+int64(seconds*1000), header, event)
	}
	return out.String()
}

func compact(t *testing.T, value any) string {
	t.Helper()
	data, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}
