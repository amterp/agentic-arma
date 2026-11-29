package playthrough_test

import (
	"reflect"
	"strings"
	"testing"

	"github.com/amterp/agentic-arma/internal/playthrough"
)

const tailOpen = `{"n":0,"wall_unix_ms":1764432913000,"format":1,"pid":4242,"extension":"aarma test","generation":"game-1","e":{"k":"open","mission_name":"hold","world":"VR","in_preview":"true","player_id":"p1","utc":"2026-11-29T16:15:13.000Z"}}`

func tailKill(n string) string {
	return `{"n":` + n + `,"wall_unix_ms":1764432914000,"e":{"k":"kill","sim_s":"4.000","killed_id":"u9","killer_id":"p1"}}`
}

// A recording read as it grows gives the records and problems a whole read
// gives, wherever the bytes are split.
func TestTailReadsWhatReadReads(t *testing.T) {
	const longest = playthrough.MaxLineBytes + 512
	padded := func(length int) string {
		line := `{"n":9,"wall_unix_ms":1,"e":{"k":"chat","sim_s":"5.000","text":"`
		return line + strings.Repeat("x", length-len(line)-3) + `"}}`
	}
	for name, text := range map[string]string{
		"plain":                 tailOpen + "\n" + tailKill("1") + "\n" + tailKill("2") + "\n",
		"carriage returns":      tailOpen + "\r\n" + tailKill("1") + "\r\n",
		"a bad line and a gap":  tailOpen + "\nnot json\n" + tailKill("5") + "\n" + `{"n":6,"wall_unix_ms":1,"e":{"k":"new_kind","sim_s":"1.000"}}` + "\n",
		"a line too long":       tailOpen + "\n" + padded(longest) + "\n" + tailKill("1") + "\n",
		"the longest line":      tailOpen + "\n" + padded(longest-1) + "\n" + tailKill("1") + "\n",
		"an open with no world": strings.Replace(tailOpen, `"world":"VR",`, "", 1) + "\n" + tailKill("1") + "\n",
	} {
		t.Run(name, func(t *testing.T) {
			whole, err := playthrough.Read(strings.NewReader(text))
			if err != nil {
				t.Fatal(err)
			}
			for _, size := range []int{1, 7, 4096, len(text)} {
				var tail playthrough.Tail
				var records []playthrough.Record
				for rest := text; len(rest) > 0; {
					piece := rest[:min(size, len(rest))]
					rest = rest[len(piece):]
					got, err := tail.Feed([]byte(piece))
					if err != nil {
						t.Fatalf("pieces of %d: %v", size, err)
					}
					records = append(records, got...)
				}
				if !reflect.DeepEqual(records, whole.Records) || !reflect.DeepEqual(tail.Recording().Problems, whole.Problems) {
					t.Fatalf("pieces of %d: %d records and %+v, a whole read gives %d and %+v",
						size, len(records), tail.Recording().Problems, len(whole.Records), whole.Problems)
				}
			}
		})
	}
}

func TestTailHoldsBackALineWithNoLineBreakAndRefusesWhatIsNoRecording(t *testing.T) {
	var tail playthrough.Tail
	records, err := tail.Feed([]byte(tailOpen + "\n" + tailKill("1")))
	if err != nil || len(records) != 0 || tail.Lines() != 1 {
		t.Fatalf("a line with no line break: %d records, %d lines, %v", len(records), tail.Lines(), err)
	}
	if records, _ = tail.Feed([]byte("\n")); len(records) != 1 || records[0].FileLine != 2 {
		t.Fatalf("the line once its break came: %+v", records)
	}
	for name, first := range map[string]string{"not a recording": "hello\n", "too long": strings.Repeat("x", playthrough.MaxLineBytes+600) + "\n"} {
		var tail playthrough.Tail
		if _, err := tail.Feed([]byte(first)); err == nil || tail.Started() {
			t.Fatalf("%s: err %v, started %t", name, err, tail.Started())
		}
	}
}
