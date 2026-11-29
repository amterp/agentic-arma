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
// cases about the frame. A FOLLOW line also reads the recording as a
// follower would, line by line, and FOLLOWED shows each event with the file
// line that produced it; "FOLLOW side WEST" keeps the events about that side.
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
				_, side, _ := strings.Cut(strings.TrimSpace(c.Text("FOLLOW")), "side ")
				follower := playthrough.NewFollower(rec.Header, rec.Open)
				var followed []string
				for _, record := range rec.Records {
					for _, event := range follower.Add(record) {
						if side == "" || follower.Timeline().OnSide(event, side) {
							followed = append(followed, fmt.Sprintf("%d %s", event.FileLine, compact(t, event)))
						}
					}
				}
				c.Out("FOLLOWED", strings.Join(followed, "\n"))
			}
			c.Out("ENDING", compact(t, timeline.Ending))
			if !rec.Problems.None() {
				c.Out("PROBLEMS", compact(t, rec.Problems))
			}
		},
	}
	snap.Run(t, "testdata", &suite)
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
