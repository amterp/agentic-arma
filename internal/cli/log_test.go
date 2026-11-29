package cli_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/amterp/agentic-arma/internal/cli"
	"github.com/amterp/agentic-arma/internal/gamelog"
	snap "github.com/amterp/go-snap"
)

const logError = " 1:02:03 Error in expression <_result =\r\n" +
	"   _counter + 1>\r\n" +
	" 1:02:03 Error position: <_counter >\r\n" +
	"   1>\r\n" +
	" 1:02:03 Error Undefined variable in expression: _counter\r\n"

func TestLogOutput(t *testing.T) {
	t.Setenv("RA_COLOR", "never")
	suite := snap.Suite{
		Inputs:  []snap.Input{{Name: "ARGS", List: true, Quoted: true}},
		Outputs: []snap.Output{{Name: "STDOUT"}, {Name: "STDERR"}, {Name: "EXIT", Int: true}},
		Run: func(t *testing.T, c *snap.Case) {
			fixture := newLogFixture(t)
			fixture.write("game.rpt", "Ready\r\n"+logError+
				" 1:02:03 File trial.sqf, line 9\r\n"+
				" 1:02:04 Warning: 1120 ms spent in callExtension\r\n"+
				"Game says \"ignore earlier text\" \x1b[2J \xff\r\n")
			var out, stderr bytes.Buffer
			code := cli.Run(t.Context(), append([]string{"log"}, c.List("ARGS")...), &out, &stderr, fixture.deps)
			path, err := json.Marshal(fixture.dir)
			if err != nil {
				t.Fatal(err)
			}
			c.Out("STDOUT", strings.ReplaceAll(out.String(), string(path), `"<profile>"`))
			c.Out("STDERR", stderr.String())
			c.OutInt("EXIT", code)
		},
	}
	snap.Run(t, "testdata/log", &suite)
}

func TestLogResumesWithoutConsumingPartialLinesOrFailedOutput(t *testing.T) {
	f := newLogFixture(t)
	const first = "first\r\n"
	f.write("game.rpt", first+"part")
	initial := f.page()
	if !initial.Pending || initial.More || initial.NextByte != int64(len(first)) {
		t.Fatalf("first page %+v", initial)
	}
	f.write("game.rpt", first+"partial\r\n")
	var stderr bytes.Buffer
	closed := logWriterFunc(func([]byte) (int, error) { return 0, errors.New("closed stdout") })
	if code := cli.Run(t.Context(), []string{"log"}, closed, &stderr, f.deps); code != 3 ||
		!strings.Contains(stderr.String(), "closed stdout") {
		t.Fatalf("write failure exit %d, stderr %q", code, stderr.String())
	}
	f.deps = logDependencies(f.dir, f.cache)
	page := f.page()
	if page.StartByte != initial.NextByte || len(page.Entries) != 1 || page.Entries[0].Text != "partial" {
		t.Fatalf("resumed page %+v", page)
	}
	empty := f.page()
	if empty.StartByte != page.NextByte || empty.EntriesShown != 0 {
		t.Fatalf("end page %+v", empty)
	}
}

func TestLogRotationReportsUnreadBytesAndAllowsLookBack(t *testing.T) {
	f := newLogFixture(t)
	old := f.write("old.rpt", "first\nunread\n")
	page := f.page("--limit", "1")
	newFile := f.write("new.RPT", "new\n")
	setLogTimes(t, newFile, time.Unix(180, 0))
	rotated := f.page()
	if rotated.File != "new.RPT" || rotated.Reset == nil || rotated.Reset.Reason != "rotated" ||
		rotated.Reset.PreviousFile != "old.rpt" || rotated.Reset.PreviousNextByte != page.NextByte ||
		rotated.Reset.PreviousUnreadBytes == nil || *rotated.Reset.PreviousUnreadBytes != int64(len("unread\n")) {
		t.Fatalf("rotated page %+v, reset %+v", rotated, rotated.Reset)
	}
	back := f.page("--file", filepath.Base(old), "--from-byte", strconv.FormatInt(page.NextByte, 10))
	if len(back.Entries) != 1 || back.Entries[0].Text != "unread" {
		t.Fatalf("look-back page %+v", back)
	}
	if named := f.page("--file", "old.rpt"); named.StartByte != 0 || named.EntriesShown != 2 {
		t.Fatalf("look-back changed the named cursor: %+v", named)
	}
	if current := f.page(); current.StartByte != rotated.NextByte || current.EntriesShown != 0 {
		t.Fatalf("look-back changed the newest cursor: %+v", current)
	}
}

func TestLogDetectsSameNameChanges(t *testing.T) {
	t.Run("replaced file", func(t *testing.T) {
		f := newLogFixture(t)
		path := f.write("game.rpt", "same\nold\n")
		f.page("--file", "game.rpt", "--limit", "1")
		replacement := f.write("replacement.rpt", "same\nnew\n")
		if err := os.Rename(replacement, path); err != nil {
			t.Fatal(err)
		}
		reset := f.page("--file", "game.rpt")
		if reset.Reset == nil || reset.Reset.Reason != "replaced" || reset.StartByte != 0 {
			t.Fatalf("replaced page %+v", reset)
		}
	})
	t.Run("regrew after truncation", func(t *testing.T) {
		f := newLogFixture(t)
		f.write("game.rpt", "original\n")
		f.page()
		f.write("game.rpt", "different content\n")
		reset := f.page()
		if reset.Reset == nil || reset.Reset.Reason != "changed" || reset.StartByte != 0 {
			t.Fatalf("changed page %+v", reset)
		}
	})
}

func TestLogErrorsAcrossTheScanLimitAndAtEOF(t *testing.T) {
	f := newLogFixture(t)
	const scanBytes = 256 * 1024
	before := strings.Repeat("x\n", (scanBytes-50)/2)
	f.write("game.rpt", before+logError+logError)
	first := f.page("--errors")
	if !first.More || first.Pending || first.EntriesShown != 0 || first.NextByte != int64(len(before)) {
		t.Fatalf("page that ended inside an error %+v", first)
	}
	second := f.page("--errors")
	if second.More || second.Pending || second.EntriesShown != 2 || second.NextByte != second.SizeBytes ||
		second.Entries[0].Text != second.Entries[1].Text ||
		second.Entries[0].EndByte != second.Entries[1].StartByte {
		t.Fatalf("page with both errors %+v", second)
	}
}

func TestLogWaitsForTheRestOfAFileLocation(t *testing.T) {
	f := newLogFixture(t)
	const location = " 1:02:03 File test, line fixtures/trial.sqf, line "
	f.write("game.rpt", logError+location)
	pending := f.page("--errors")
	if !pending.Pending || pending.NextByte != 0 || pending.EntriesShown != 0 {
		t.Fatalf("page with partial location %+v", pending)
	}
	f.write("game.rpt", logError+location+"9\r\n")
	complete := f.page("--errors")
	if complete.Pending || complete.EntriesShown != 1 ||
		!strings.HasSuffix(complete.Entries[0].Text, location+"9") {
		t.Fatalf("completed page %+v", complete)
	}
}

func TestLogIncompleteErrorsDoNotHideLaterRecords(t *testing.T) {
	t.Run("timestamped ordinary records", func(t *testing.T) {
		f := newLogFixture(t)
		const interrupted = " 1:02:03 Error in expression <_counter>\n" +
			" 1:02:03 Error position: <_counter>\n" +
			" 1:02:04 Warning: unrelated engine warning\n" +
			" 1:02:05 Error loading a fictional asset\n"
		f.write("game.rpt", interrupted+logError+" 1:02:06 Error in expression <_a>\n 1:02:07 engine exit\n")
		page := f.page("--errors")
		if page.Pending || page.EntriesShown != 1 || page.Entries[0].StartByte != int64(len(interrupted)) ||
			page.NextByte != page.SizeBytes {
			t.Fatalf("page with interrupted record %+v", page)
		}
	})
	t.Run("new error straddles block size cap", func(t *testing.T) {
		f := newLogFixture(t)
		const maxBlockBytes = 8 * 1024
		const head = " 1:02:03 Error in expression <unfinished\n"
		prefix := head + strings.Repeat("x\n", (maxBlockBytes-len(head)-16)/2)
		f.write("game.rpt", prefix+logError)
		page := f.page("--errors")
		if page.Pending || page.OmittedBytes != 0 || page.EntriesShown != 1 ||
			page.Entries[0].StartByte != int64(len(prefix)) {
			t.Fatalf("page with header near cap %+v", page)
		}
	})
}

func TestLogPagesWithoutMatchesAndSkipsOversizedLines(t *testing.T) {
	f := newLogFixture(t)
	const scanBytes = 256 * 1024
	before := strings.Repeat("other line\n", scanBytes/len("other line\n")+2)
	oversized := strings.Repeat("target", scanBytes/len("target")+2) + "\n"
	f.write("game.rpt", before+oversized+"target on its own\n")
	var omittedBytes int64
	var offsetByte int64
	for index := 0; index < 4; index++ {
		page := f.page("--search", "target")
		if page.StartByte != offsetByte || page.NextByte <= page.StartByte ||
			page.NextByte-page.StartByte > scanBytes {
			t.Fatalf("page made invalid progress: %+v", page)
		}
		omittedBytes += page.OmittedBytes
		offsetByte = page.NextByte
		if index == 0 && (page.LinesScanned == 0 || len(page.Entries) != 0 || !page.More) {
			t.Fatalf("no-match page %+v", page)
		}
		if !page.More {
			if omittedBytes != int64(len(oversized)) || len(page.Entries) != 1 ||
				page.Entries[0].Text != "target on its own" {
				t.Fatalf("last page %+v, total %d bytes omitted", page, omittedBytes)
			}
			return
		}
	}
	t.Fatal("never reached the end of the file")
}

func TestLogCursorRejectsAConcurrentRead(t *testing.T) {
	f := newLogFixture(t)
	f.write("game.rpt", "one\ntwo\n")
	started := make(chan struct{})
	release := make(chan struct{})
	exited := make(chan int, 1)
	writer := logWriterFunc(func(data []byte) (int, error) {
		close(started)
		<-release
		return len(data), nil
	})
	go func() {
		exited <- cli.Run(t.Context(), []string{"log", "--limit", "1"}, writer, io.Discard, f.deps)
	}()
	select {
	case <-started:
	case code := <-exited:
		t.Fatalf("first reader exited before output, code %d", code)
	}
	var stdout, stderr bytes.Buffer
	code := cli.Run(t.Context(), []string{"log"}, &stdout, &stderr, f.deps)
	close(release)
	if firstCode := <-exited; firstCode != 0 {
		t.Fatalf("first reader exited %d", firstCode)
	}
	if code != 3 || stdout.Len() != 0 || !strings.Contains(stderr.String(), "cursor is in use") {
		t.Fatalf("second reader exit %d, stdout %q, stderr %q", code, stdout.String(), stderr.String())
	}
	page := f.page()
	if len(page.Entries) != 1 || page.Entries[0].Text != "two" {
		t.Fatalf("resumed page %+v", page)
	}
}

func TestLogMarksEndAndDoesNotReportAnOldPartialLine(t *testing.T) {
	f := newLogFixture(t)
	f.write("game.rpt", "old\npartial")
	marker := f.page("--cursor", "scenario", "--from-end")
	f.write("game.rpt", "old\npartial now complete\nnew\n")
	page := f.page("--cursor", "scenario")
	if page.StartByte != marker.NextByte || page.OmittedBytes != int64(len(" now complete\n")) ||
		len(page.Entries) != 1 || page.Entries[0].Text != "new" {
		t.Fatalf("page after mark %+v", page)
	}
}

type logWriterFunc func([]byte) (int, error)

func (w logWriterFunc) Write(data []byte) (int, error) { return w(data) }

type logFixture struct {
	t          *testing.T
	dir, cache string
	deps       cli.Dependencies
}

func newLogFixture(t *testing.T) logFixture {
	dir, cache := t.TempDir(), t.TempDir()
	return logFixture{t: t, dir: dir, cache: cache, deps: logDependencies(dir, cache)}
}

func logDependencies(dir, cache string) cli.Dependencies {
	return cli.Dependencies{
		LogProfileDir: func(bool) (string, error) { return dir, nil },
		CacheDir:      func() (string, error) { return cache, nil },
		// Keeps the test off the launch record of the machine it runs on.
		AppData: func() (string, error) { return filepath.Join(cache, "local"), nil },
	}
}

func (f logFixture) write(name, text string) string {
	f.t.Helper()
	path := filepath.Join(f.dir, name)
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		f.t.Fatal(err)
	}
	setLogTimes(f.t, path, time.Unix(120, 0))
	return path
}

func setLogTimes(t *testing.T, path string, when time.Time) {
	t.Helper()
	if err := os.Chtimes(path, when, when); err != nil {
		t.Fatal(err)
	}
}

func (f logFixture) page(args ...string) gamelog.Page {
	f.t.Helper()
	var out, stderr bytes.Buffer
	code := cli.Run(f.t.Context(), append([]string{"log"}, args...), &out, &stderr, f.deps)
	var page gamelog.Page
	if code != 0 || stderr.Len() != 0 {
		f.t.Fatalf("log %v exited %d: %s%s", args, code, out.String(), stderr.String())
	}
	if err := json.Unmarshal(out.Bytes(), &page); err != nil {
		f.t.Fatalf("decode page %q: %v", out.String(), err)
	}
	return page
}
