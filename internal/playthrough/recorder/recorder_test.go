package recorder_test

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/amterp/agentic-arma/internal/playthrough"
	"github.com/amterp/agentic-arma/internal/playthrough/format"
	"github.com/amterp/agentic-arma/internal/playthrough/recorder"
)

const openEvent = `{"k":"open","mission_name":"m","world":"VR","in_preview":"true","player_id":"p1","utc":"x"}`

type memoryFile struct {
	fs   *memoryFS
	name string
}

func (f memoryFile) Write(p []byte) (int, error) {
	if f.fs.beforeWrite != nil {
		f.fs.beforeWrite()
	}
	f.fs.mu.Lock()
	defer f.fs.mu.Unlock()
	if f.fs.writeErr != nil {
		return 0, f.fs.writeErr
	}
	f.fs.files[f.name].Write(p)
	return len(p), nil
}

func (f memoryFile) Close() error {
	f.fs.mu.Lock()
	defer f.fs.mu.Unlock()
	f.fs.closed = append(f.fs.closed, f.name)
	return nil
}

// memoryFS is the disk as the recorder may use it. sizes holds files that
// exist only as a size, for filling the directory to a limit.
type memoryFS struct {
	mu          sync.Mutex
	files       map[string]*bytes.Buffer
	sizes       map[string]int64
	closed      []string
	madeDir     bool
	writeErr    error
	beforeWrite func()
}

func (m *memoryFS) MakeDir() error { m.madeDir = true; return nil }

func (m *memoryFS) List() ([]recorder.File, error) {
	if !m.madeDir {
		return nil, fs.ErrNotExist
	}
	var out []recorder.File
	for name, text := range m.files {
		out = append(out, recorder.File{Name: name, SizeBytes: int64(text.Len())})
	}
	for name, size := range m.sizes {
		out = append(out, recorder.File{Name: name, SizeBytes: size})
	}
	return out, nil
}

func (m *memoryFS) CreateNew(name string) (io.WriteCloser, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, taken := m.files[name]; taken {
		return nil, fs.ErrExist
	}
	m.files[name] = &bytes.Buffer{}
	return memoryFile{fs: m, name: name}, nil
}

func (m *memoryFS) text(id string) string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.files[id+format.FileSuffix].String()
}

type fixture struct {
	fs      *memoryFS
	now     time.Time
	randoms []string
	*recorder.Recorder
}

func newFixture(queueLines int) *fixture {
	f := &fixture{
		fs:      &memoryFS{files: map[string]*bytes.Buffer{}, sizes: map[string]int64{}},
		now:     time.Date(2026, 11, 29, 16, 15, 13, 0, time.UTC),
		randoms: []string{"aaaaaaaa", "bbbbbbbb", "cccccccc"},
	}
	f.Recorder = recorder.New(recorder.Config{
		FS:  f.fs,
		Now: func() time.Time { return f.now },
		RandomName: func() string {
			name := f.randoms[0]
			f.randoms = f.randoms[1:]
			return name
		},
		QueueLines: queueLines,
	})
	return f
}

var header = recorder.Header{PID: 4242, Extension: `aarma "dev"`, Generation: "gen-1"}

func feedback(text string) string {
	return fmt.Sprintf(`{"k":"feedback","sim_s":"1.000","text":%q}`, text)
}

func TestARecordingIsFramedAndReadsBack(t *testing.T) {
	for _, queueLines := range []int{0, 8} {
		t.Run(fmt.Sprintf("queue of %d", queueLines), func(t *testing.T) {
			f := newFixture(queueLines)
			id, err := f.Open(header, "1", openEvent)
			if err != nil {
				t.Fatal(err)
			}
			if id != "20261129T161513Z-aaaaaaaa" {
				t.Fatalf("id = %q", id)
			}
			if got := f.fs.text(id); !strings.HasSuffix(got, "}\n") || strings.Count(got, "\n") != 1 {
				t.Fatalf("line 0 is not on disk when Open returns: %q", got)
			}
			f.now = f.now.Add(1500 * time.Millisecond)
			if !f.Append("1", feedback("first")) {
				t.Fatal("a valid line was refused")
			}
			f.Close()
			want := `{"n":0,"wall_unix_ms":1795968913000,"format":1,"pid":4242,"extension":"aarma \"dev\"","generation":"gen-1","e":` + openEvent + "}\n" +
				`{"n":1,"wall_unix_ms":1795968914500,"e":` + feedback("first") + "}\n"
			if got := f.fs.text(id); got != want {
				t.Fatalf("file:\n%s\nwant:\n%s", got, want)
			}
			rec, err := playthrough.Read(strings.NewReader(f.fs.text(id)))
			if err != nil || !rec.Problems.None() || len(rec.Records) != 1 || rec.Header.Generation != "gen-1" {
				t.Fatalf("the reader does not take the writer's file: %v %+v", err, rec)
			}
			if len(f.fs.closed) != 1 {
				t.Fatalf("closed %v", f.fs.closed)
			}
		})
	}
}

func TestTextThatIsNotAnEventIsRefused(t *testing.T) {
	f := newFixture(0)
	if _, err := f.Open(header, "2", openEvent); !errors.Is(err, recorder.ErrInvalid) {
		t.Fatalf("another format version: %v", err)
	}
	if len(f.fs.files) != 0 {
		t.Fatal("a refused open made a file")
	}
	id, err := f.Open(header, "1", openEvent)
	if err != nil {
		t.Fatal(err)
	}
	before := f.fs.text(id)
	for name, event := range map[string]string{
		"not JSON":          `{"k":`,
		"not an object":     `"text"`,
		"a line break":      "{\"k\":\"chat\",\n\"text\":\"x\"}",
		"a carriage return": "{\"k\":\"chat\",\r\"text\":\"x\"}",
		"empty":             "",
		"over the limit":    feedback(strings.Repeat("x", format.MaxLineBytes)),
	} {
		if f.Append("1", event) {
			t.Errorf("%s was taken", name)
		}
	}
	if f.Append("2", feedback("x")) {
		t.Error("a line of another format version was taken")
	}
	if got := f.fs.text(id); got != before {
		t.Fatalf("a refused line reached the file: %q", got)
	}
	atLimit := feedback(strings.Repeat("x", format.MaxLineBytes-len(feedback(""))))
	if len(atLimit) != format.MaxLineBytes || !f.Append("1", atLimit) {
		t.Fatal("a line of exactly the limit was refused")
	}
}

func TestNothingIsTakenWithoutAnOpenRecording(t *testing.T) {
	f := newFixture(0)
	if f.Append("1", feedback("x")) {
		t.Fatal("a line was taken before any open")
	}
	if _, err := f.Open(header, "1", openEvent); err != nil {
		t.Fatal(err)
	}
	f.Close()
	f.Close()
	if f.Append("1", feedback("x")) {
		t.Fatal("a line was taken after close")
	}
}

func TestASecondOpenClosesTheFirst(t *testing.T) {
	f := newFixture(0)
	first, _ := f.Open(header, "1", openEvent)
	second, err := f.Open(header, "1", openEvent)
	if err != nil || second != "20261129T161513Z-bbbbbbbb" {
		t.Fatalf("second open: %q %v", second, err)
	}
	f.Append("1", feedback("x"))
	if strings.Contains(f.fs.text(first), "feedback") || !strings.Contains(f.fs.text(second), "feedback") {
		t.Fatal("the line went to the first recording")
	}
	if len(f.fs.closed) != 1 || f.fs.closed[0] != first+format.FileSuffix {
		t.Fatalf("closed %v", f.fs.closed)
	}
}

func TestANameAlreadyTakenIsNeverOpened(t *testing.T) {
	f := newFixture(0)
	f.fs.files["20261129T161513Z-aaaaaaaa.jsonl"] = bytes.NewBufferString("someone else's")
	if _, err := f.Open(header, "1", openEvent); !errors.Is(err, fs.ErrExist) {
		t.Fatalf("err = %v", err)
	}
	if got := f.fs.text("20261129T161513Z-aaaaaaaa"); got != "someone else's" {
		t.Fatalf("the existing file was written: %q", got)
	}
}

func TestAFullDirectoryOpensNoRecording(t *testing.T) {
	name := func(i int) string { return fmt.Sprintf("20261101T000000Z-%s.jsonl", base32Name(i)) }
	t.Run("by count, with empty files", func(t *testing.T) {
		f := newFixture(0)
		for i := range format.MaxStoreFiles - 1 {
			f.fs.sizes[name(i)] = 0
		}
		f.fs.sizes["notes.txt"] = 1 << 40
		if _, err := f.Open(header, "1", openEvent); err != nil {
			t.Fatalf("one below the limit: %v", err)
		}
		if _, err := f.Open(header, "1", openEvent); !errors.Is(err, recorder.ErrFull) {
			t.Fatalf("at the limit: %v", err)
		}
	})
	t.Run("by size", func(t *testing.T) {
		f := newFixture(0)
		f.fs.sizes[name(0)] = format.MaxStoreBytes - format.MinFileAccountBytes
		if _, err := f.Open(header, "1", openEvent); err != nil {
			t.Fatalf("below the limit: %v", err)
		}
		// The recording just opened is small and counts as 64 KiB.
		if _, err := f.Open(header, "1", openEvent); !errors.Is(err, recorder.ErrFull) {
			t.Fatalf("at the limit: %v", err)
		}
	})
}

func base32Name(i int) string {
	const alphabet = "abcdefghijklmnopqrstuvwxyz234567"
	name := make([]byte, 8)
	for at := range name {
		name[at] = alphabet[i%32]
		i /= 32
	}
	return string(name)
}

func TestAFileStopsAtItsLimitWithACutLine(t *testing.T) {
	f := newFixture(0)
	id, _ := f.Open(header, "1", openEvent)
	big := feedback(strings.Repeat("x", format.MaxLineBytes-100))
	taken := 0
	for f.Append("1", big) {
		taken++
	}
	text := f.fs.text(id)
	if len(text) > format.MaxFileBytes {
		t.Fatalf("the file is %d bytes", len(text))
	}
	lines := strings.Split(strings.TrimSuffix(text, "\n"), "\n")
	if want := fmt.Sprintf(`{"n":%d,"wall_unix_ms":1795968913000,"cut":"file_limit"}`, taken+1); lines[len(lines)-1] != want {
		t.Fatalf("last line %q, want %q", lines[len(lines)-1], want)
	}
	if taken < 1000 || f.Append("1", feedback("small")) {
		t.Fatalf("took %d lines, then took one after the cut", taken)
	}
}

func TestAFullQueueDropsLinesAndTheNextLineCountsThem(t *testing.T) {
	f := newFixture(2)
	writing, release := make(chan struct{}, 16), make(chan struct{})
	id, _ := f.Open(header, "1", openEvent)
	f.fs.beforeWrite = func() { writing <- struct{}{}; <-release }
	f.Append("1", feedback("in the writer"))
	<-writing
	took := []bool{f.Append("1", feedback("queued 1")), f.Append("1", feedback("queued 2")),
		f.Append("1", feedback("dropped 1")), f.Append("1", feedback("dropped 2"))}
	if fmt.Sprint(took) != "[true true false false]" {
		t.Fatalf("took %v", took)
	}
	close(release)
	for range 2 {
		<-writing
	}
	if !f.Append("1", feedback("after")) {
		t.Fatal("a line was refused once the queue had room")
	}
	f.Close()
	rec, err := playthrough.Read(strings.NewReader(f.fs.text(id)))
	if err != nil {
		t.Fatal(err)
	}
	if rec.Problems.Dropped != 2 || rec.Problems.MissingLines != 2 || len(rec.Records) != 4 {
		t.Fatalf("problems %+v, %d records", rec.Problems, len(rec.Records))
	}
	if last := rec.Records[3]; last.N != 6 || last.Dropped != 2 {
		t.Fatalf("the line after the drop: %+v", last.Line)
	}
}

func TestCloseDoesNotWaitForAStuckDisk(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFixture(4)
		release := make(chan struct{})
		id, _ := f.Open(header, "1", openEvent)
		f.fs.beforeWrite = func() { <-release }
		f.Append("1", feedback("stuck"))
		f.Append("1", feedback("never written"))
		start := time.Now()
		f.Close()
		if waited := time.Since(start); waited != 250*time.Millisecond {
			t.Fatalf("Close waited %v", waited)
		}
		close(release)
		synctest.Wait()
		text := f.fs.text(id)
		if !strings.Contains(text, "stuck") || strings.Contains(text, "never written") {
			t.Fatalf("file: %q", text)
		}
		if len(f.fs.closed) != 1 {
			t.Fatal("the file was left open")
		}
	})
}

func TestAWriteErrorStopsTheRecording(t *testing.T) {
	f := newFixture(0)
	f.Open(header, "1", openEvent)
	f.fs.writeErr = errors.New("disk full")
	if f.Append("1", feedback("x")) {
		t.Fatal("a line that failed to write was reported as taken")
	}
	f.fs.writeErr = nil
	if f.Append("1", feedback("y")) {
		t.Fatal("the recording went on after a failed write")
	}
}
