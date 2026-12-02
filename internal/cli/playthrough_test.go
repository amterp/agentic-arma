package cli_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/amterp/agentic-arma/internal/cli"
	"github.com/amterp/agentic-arma/internal/game"
	"github.com/amterp/agentic-arma/internal/playthrough/format"
	"github.com/amterp/agentic-arma/internal/workspace"
	snap "github.com/amterp/go-snap"
)

// TestPlaythrough runs one playthrough command against a store of
// hand-written recordings.
//
// RECORDINGS holds the store's files. A line "# <id>" starts a recording,
// and each line after it is one event, framed here as the extension would:
// numbered, with a wall clock of the ID's time plus the event's mission
// time. A line that starts with {"n": is written as it stands, and
// "# <id> sparse <bytes>" makes a file of that size with nothing in it.
//
// SCENE lines set up the workspace "lap", whose first copy's folder is
// <LAP> in a recording:
//
//	edit-after-start          a file in the copy is modified after every recording began
//	note-revision <time>      a workspace command read the copy's digest at that RFC 3339 time
//	resave-after-start        the mission file is written again with the contents it had
//	sync                      a second copy is made and selected; the first is kept
//	link-gone                 <LINK> names the folder the game would have used, which no longer exists
//	remove-copy               the first copy is deleted
//	git-checkout              Local AppData is inside a git checkout
//	test-recordings <n> <days>  n recordings of bridge-started previews, a minute apart, the newest that many days old
//	report <file> <token>     a game report holding the recorder's marker with that token
//	feedback-png <path>       a feedback image at a path relative to the test root
func TestPlaythrough(t *testing.T) {
	t.Setenv("RA_COLOR", "never")
	suite := snap.Suite{
		Inputs:  []snap.Input{{Name: "NOW"}, {Name: "SCENE", List: true}, {Name: "RECORDINGS", List: true}, {Name: "ARGS", List: true}},
		Outputs: []snap.Output{{Name: "STDOUT"}, {Name: "STDERR"}, {Name: "EXIT", Int: true}, {Name: "STORE"}},
		Run:     runPlaythroughCase,
	}
	snap.Run(t, "testdata/playthrough", &suite)
}

const playthroughHeader = `"format":1,"pid":4242,"extension":"aarma test","generation":"game-1",`

func frameRecording(t *testing.T, id string, lines []string) string {
	t.Helper()
	start, ok := format.ParseID(id)
	if !ok {
		t.Fatalf("%q is not a playthrough ID", id)
	}
	var out strings.Builder
	for n, line := range lines {
		if strings.HasPrefix(line, `{"n":`) {
			out.WriteString(line + "\n")
			continue
		}
		var fields struct {
			SimS string `json:"sim_s"`
		}
		if err := json.Unmarshal([]byte(line), &fields); err != nil {
			t.Fatalf("%s event %d: %v", id, n, err)
		}
		seconds, _ := strconv.ParseFloat(fields.SimS, 64)
		header := ""
		if n == 0 {
			header = playthroughHeader
		}
		fmt.Fprintf(&out, `{"n":%d,"wall_unix_ms":%d,%s"e":%s}`+"\n", n, start.UnixMilli()+int64(seconds*1000), header, line)
	}
	return out.String()
}

func runPlaythroughCase(t *testing.T, c *snap.Case) {
	root := longTempDir(t)
	local := filepath.Join(root, "local")
	storeDir := filepath.Join(local, "aarma", "playthroughs")
	profile := filepath.Join(local, "aarma", "profile")
	write := func(path, body string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	if c.Has("NOW") {
		var err error
		now, err = time.Parse(time.RFC3339, strings.TrimSpace(c.Text("NOW")))
		must(err)
	}

	write(filepath.Join(root, "source", "lap.vr", "mission.sqm"), "version=1;\n")
	write(filepath.Join(root, "source", "lap.vr", "init.sqf"), "hint 'one';\n")
	ids := []string{"copy1", "copy2"}
	workspaces := workspace.Store{RootDir: filepath.Join(local, "aarma", "workspaces"), NewID: func() string {
		id := ids[0]
		ids = ids[1:]
		return id
	}}
	created, err := workspaces.Create(t.Context(), "lap", filepath.Join(root, "source", "lap.vr"))
	must(err)
	lap := filepath.Dir(created.MissionPath)
	touch := func(dir string, at time.Time) {
		must(filepath.WalkDir(dir, func(path string, _ os.DirEntry, err error) error {
			if err != nil {
				return err
			}
			return os.Chtimes(path, at, at)
		}))
	}
	// Recordings begin long after the copy was made unless a scene says otherwise.
	touch(lap, time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC))
	link := filepath.Join(profile, "missions", "aarma-lap-copy1.vr")

	for _, line := range c.List("SCENE") {
		words := strings.Fields(line)
		switch words[0] {
		case "edit-after-start":
			write(filepath.Join(lap, "init.sqf"), "hint 'two';\n")
			must(os.Chtimes(filepath.Join(lap, "init.sqf"), now, now))
		case "note-revision":
			at, err := time.Parse(time.RFC3339, words[1])
			must(err)
			active, err := workspaces.Active(t.Context(), "lap")
			must(err)
			revision, err := active.Revision(t.Context())
			must(err)
			must(active.NoteRevision(revision, at))
			active.Close()
		case "resave-after-start":
			write(filepath.Join(lap, "mission.sqm"), "version=1;\n")
			must(os.Chtimes(filepath.Join(lap, "mission.sqm"), now, now))
		case "sync":
			write(filepath.Join(root, "source", "lap.vr", "init.sqf"), "hint 'three';\n")
			_, err := workspaces.Sync(t.Context(), "lap", filepath.Join(root, "source", "lap.vr"), nil,
				func(context.Context, workspace.Candidate) error { return nil })
			must(err)
		case "link-gone":
		case "remove-copy":
			must(os.RemoveAll(filepath.Dir(lap)))
		case "git-checkout":
			write(filepath.Join(local, ".git", "HEAD"), "ref: refs/heads/main\n")
		case "test-recordings":
			count, _ := strconv.Atoi(words[1])
			days, _ := strconv.Atoi(words[2])
			newest := now.Add(-time.Duration(days) * 24 * time.Hour)
			for i := range count {
				id := format.NewID(newest.Add(-time.Duration(i)*time.Minute), "testtest")
				write(filepath.Join(storeDir, id+format.FileSuffix), frameRecording(t, id, []string{
					`{"k":"open","mission_name":"lap","world":"VR","in_preview":"true","preview_serial":"1","preview_request_id":"request-1","editor_unsaved":"false","player_id":"p1","utc":"x"}`}))
			}
		case "report":
			write(filepath.Join(profile, words[1]), "12:00:00 engine line\r\n12:00:01 \"aarma playthrough marker "+words[2]+"\"\r\n12:00:02 Error in expression <x>\r\n")
		case "feedback-png":
			_, path, _ := strings.Cut(line, " ")
			writeFeedbackPNG(t, filepath.Join(root, filepath.FromSlash(path)))
		default:
			t.Fatalf("unknown SCENE line %q", line)
		}
	}

	place := strings.NewReplacer("<LAP>", jsonPath(lap), "<LINK>", jsonPath(link), "<ROOT>", jsonPath(root))
	var id string
	var lines []string
	flush := func() {
		if id != "" {
			write(filepath.Join(storeDir, id+format.FileSuffix), frameRecording(t, id, lines))
		}
		id, lines = "", nil
	}
	for _, line := range c.List("RECORDINGS") {
		if name, found := strings.CutPrefix(line, "# "); found {
			flush()
			words := strings.Fields(name)
			if len(words) == 3 && words[1] == "sparse" {
				size, _ := strconv.ParseInt(words[2], 10, 64)
				write(filepath.Join(storeDir, words[0]+format.FileSuffix), "")
				must(os.Truncate(filepath.Join(storeDir, words[0]+format.FileSuffix), size))
				continue
			}
			id = words[0]
			continue
		}
		lines = append(lines, place.Replace(line))
	}
	flush()

	deps := cli.Dependencies{
		AppData: func() (string, error) { return local, nil },
		Clock:   game.Clock{Now: func() time.Time { return now }},
		Game:    &fakeHost{root: root},
	}
	var args []string
	for _, arg := range c.List("ARGS") {
		args = append(args, place.Replace(arg))
	}
	var stdout, stderr bytes.Buffer
	code := cli.Run(t.Context(), args, &stdout, &stderr, deps)

	// One spelling of a path below the case's directory for every system,
	// as the scenario snapshots have.
	below := regexp.MustCompile(`<ROOT>(?:[^\s"',;\\]|\\[^"])*`)
	quotedBelow := regexp.MustCompile(`"<ROOT>(?:[^"\\\n]|\\\\)*"`)
	clean := func(text string) string {
		for _, spelling := range []string{jsonPath(jsonPath(root)), jsonPath(root), root} {
			text = strings.ReplaceAll(text, spelling, "<ROOT>")
		}
		separators := func(path string) string {
			for _, separator := range []string{`\\\\`, `\\`, `\`} {
				path = strings.ReplaceAll(path, separator, "/")
			}
			return path
		}
		return below.ReplaceAllStringFunc(quotedBelow.ReplaceAllStringFunc(text, separators), separators)
	}
	out := stdout.String()
	var indented bytes.Buffer
	if json.Indent(&indented, stdout.Bytes(), "", "  ") == nil {
		out = indented.String()
	}
	if strings.Contains(strings.Join(c.List("RECORDINGS"), "\n"), "<L") {
		// A recording that names the case's directory varies in size with it.
		out = regexp.MustCompile(`"size_bytes": \d+`).ReplaceAllString(out, `"size_bytes": "<VARIES>"`)
	}
	c.Out("STDOUT", clean(out))
	c.Out("STDERR", clean(stderr.String()))
	c.OutInt("EXIT", code)
	files, _ := os.ReadDir(storeDir)
	var left []string
	for _, file := range files {
		left = append(left, file.Name())
	}
	sort.Strings(left)
	if len(left) > 6 {
		left = append(left[:3], fmt.Sprintf("... %d more ...", len(left)-6), left[len(left)-3], left[len(left)-2], left[len(left)-1])
	}
	c.Out("STORE", strings.Join(left, "\n"))
}

func writeFeedbackPNG(t *testing.T, path string) {
	t.Helper()
	var body bytes.Buffer
	if err := png.Encode(&body, image.NewRGBA(image.Rect(0, 0, 1, 1))); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, body.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
}

// jsonPath spells a path as it stands inside a JSON string.
func jsonPath(path string) string {
	text, _ := json.Marshal(path)
	return strings.Trim(string(text), `"`)
}

func TestPlaythroughFeedbackRetainsEventsNearDenseSamples(t *testing.T) {
	root := longTempDir(t)
	store := filepath.Join(root, "aarma", "playthroughs")
	if err := os.MkdirAll(store, 0o700); err != nil {
		t.Fatal(err)
	}
	id := "20261130T090000Z-bbbbbbbb"
	lines := []string{
		`{"k":"open","mission_name":"Patrol","world":"VR","in_preview":"true","player_id":"p","utc":"x"}`,
		`{"k":"kill","sim_s":"19.9","killed_id":"q","killer_id":"p"}`,
		`{"k":"feedback","sim_s":"20","text":"What happened before this?"}`,
	}
	for _, simS := range []int{21, 26, 31} {
		rows := make([][]string, 70)
		for i := range rows {
			rows[i] = []string{strconv.Itoa(i), "p", strconv.Itoa(simS), "20", "1", "MOVE", "MOVE", "50", "20", "1"}
		}
		encoded, err := json.Marshal(rows)
		if err != nil {
			t.Fatal(err)
		}
		lines = append(lines, fmt.Sprintf(`{"k":"group_orders","sim_s":"%d","rows":%s}`, simS, encoded))
	}
	path := filepath.Join(store, id+format.FileSuffix)
	if err := os.WriteFile(path, []byte(frameRecording(t, id, lines)), 0o600); err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	deps := cli.Dependencies{
		AppData: func() (string, error) { return root, nil },
		Clock:   game.Clock{Now: func() time.Time { return time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC) }},
		Game:    &fakeHost{root: root},
	}
	if code := cli.Run(t.Context(), []string{"playthrough", "feedback", id}, &stdout, &stderr, deps); code != 0 {
		t.Fatalf("feedback exited %d: %s", code, stderr.String())
	}
	var response struct {
		Feedback []struct {
			EventsOmitted int `json:"events_omitted"`
			Timeline      struct {
				Events []struct {
					Kind string `json:"kind"`
				} `json:"events"`
			} `json:"timeline"`
		} `json:"feedback"`
	}
	if err := json.Unmarshal(stdout.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	if len(response.Feedback) != 1 {
		t.Fatalf("got %d feedback messages", len(response.Feedback))
	}
	feedback := response.Feedback[0]
	events := feedback.Timeline.Events
	if len(events) != 200 || feedback.EventsOmitted != 11 || events[0].Kind != "kill" {
		t.Fatalf("got %d events, omitted %d, first events %v", len(events), feedback.EventsOmitted, events[:min(1, len(events))])
	}
}
