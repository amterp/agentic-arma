// Package recorder writes playthrough recordings: it frames each event the
// addon sends and appends it to one file. It is the whole of what the
// extension can do to the disk, so it takes no path and no name from its
// caller, never reads a file back, and reaches the disk only through FS.
package recorder

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/amterp/agentic-arma/internal/playthrough/format"
)

// File is one entry of the recording directory.
type File struct {
	Name      string
	SizeBytes int64
}

// FS is everything the recorder asks of the disk.
type FS interface {
	MakeDir() error
	List() ([]File, error)
	// CreateNew makes a file that does not exist yet and opens it for
	// appending. It fails if the name is taken.
	CreateNew(name string) (io.WriteCloser, error)
}

var (
	// ErrFull means the directory is at its limit, so no recording opens
	// until the user removes some.
	ErrFull = errors.New("the playthrough directory is full")
	// ErrInvalid means the caller's text is not an event this format takes.
	ErrInvalid = errors.New("the text is not a recording event of this format")
)

const (
	DefaultQueueLines = 4096
	closeDrainTimeout = 250 * time.Millisecond
	// cutLineRoomBytes is kept free below the file limit for the line that
	// says the file was cut.
	cutLineRoomBytes = 128
)

// Header is what the extension knows about itself, written into line 0.
type Header struct {
	PID        int
	Extension  string
	Generation string
}

type Config struct {
	FS  FS
	Now func() time.Time
	// RandomName returns eight random base32 characters.
	RandomName func() string
	// QueueLines bounds the lines waiting for the writing goroutine, so a
	// slow disk never holds the game's thread. Zero writes each line inside
	// Append instead and starts no goroutine.
	QueueLines int
}

type Recorder struct {
	config Config
	mu     sync.Mutex
	open   *recording
}

func New(config Config) *Recorder {
	return &Recorder{config: config}
}

type queued struct {
	n          int64
	wallUnixMs int64
	dropped    int64
	event      string
}

type recording struct {
	file  io.WriteCloser
	queue chan queued
	done  chan struct{}

	// Guarded by the recorder's mutex.
	nextN   int64
	dropped int64

	// Guarded by state.
	state     sync.Mutex
	sizeBytes int64
	stopped   bool
}

// Open starts a new recording whose first line holds the header and the
// addon's open event, and returns its ID. A recording still open is closed
// first.
func (r *Recorder) Open(header Header, formatVersion, event string) (string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.closeOpen()
	if !validEvent(formatVersion, event) {
		return "", ErrInvalid
	}
	if err := r.config.FS.MakeDir(); err != nil {
		return "", err
	}
	files, err := r.config.FS.List()
	if err != nil {
		return "", err
	}
	if full(files) {
		return "", ErrFull
	}
	now := r.config.Now()
	id := format.NewID(now, r.config.RandomName())
	file, err := r.config.FS.CreateNew(id + format.FileSuffix)
	if err != nil {
		return "", err
	}
	extension, _ := json.Marshal(header.Extension)
	generation, _ := json.Marshal(header.Generation)
	var first bytes.Buffer
	first.WriteString(`{"n":0,"wall_unix_ms":`)
	first.WriteString(strconv.FormatInt(now.UnixMilli(), 10))
	first.WriteString(`,"format":` + strconv.Itoa(format.FormatVersion))
	first.WriteString(`,"pid":` + strconv.Itoa(header.PID))
	first.WriteString(`,"extension":`)
	first.Write(extension)
	first.WriteString(`,"generation":`)
	first.Write(generation)
	first.WriteString(`,"e":` + event + "}\n")
	if _, err := file.Write(first.Bytes()); err != nil {
		file.Close()
		return "", err
	}
	rec := &recording{file: file, nextN: 1, sizeBytes: int64(first.Len())}
	if r.config.QueueLines > 0 {
		rec.queue = make(chan queued, r.config.QueueLines)
		rec.done = make(chan struct{})
		go rec.drain()
	}
	r.open = rec
	return id, nil
}

// Append adds one event to the open recording and reports whether it was
// taken. It never waits for the disk when the recorder has a queue: a line
// that finds the queue full is dropped, and the next line written says how
// many were.
func (r *Recorder) Append(formatVersion, event string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	rec := r.open
	if rec == nil || !validEvent(formatVersion, event) || rec.isStopped() {
		return false
	}
	line := queued{n: rec.nextN, wallUnixMs: r.config.Now().UnixMilli(), dropped: rec.dropped, event: event}
	rec.nextN++
	if rec.queue == nil {
		rec.write(line)
		return !rec.isStopped()
	}
	select {
	case rec.queue <- line:
		rec.dropped = 0
		return true
	default:
		rec.dropped++
		return false
	}
}

// Close ends the open recording. Lines the writing goroutine has not
// written within a quarter of a second are lost, and the file ends there.
func (r *Recorder) Close() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.closeOpen()
}

func (r *Recorder) closeOpen() {
	rec := r.open
	if rec == nil {
		return
	}
	r.open = nil
	if rec.queue == nil {
		rec.file.Close()
		return
	}
	close(rec.queue)
	timeout := time.NewTimer(closeDrainTimeout)
	defer timeout.Stop()
	select {
	case <-rec.done:
	case <-timeout.C:
		// The goroutine still owns the file and closes it when the write it
		// is in returns.
		rec.stop()
	}
}

func (rec *recording) drain() {
	defer close(rec.done)
	defer rec.file.Close()
	// A panic here would take the game down with it.
	defer func() { _ = recover() }()
	for line := range rec.queue {
		rec.write(line)
	}
}

func (rec *recording) isStopped() bool {
	rec.state.Lock()
	defer rec.state.Unlock()
	return rec.stopped
}

func (rec *recording) stop() {
	rec.state.Lock()
	defer rec.state.Unlock()
	rec.stopped = true
}

func (rec *recording) write(line queued) {
	rec.state.Lock()
	if rec.stopped {
		rec.state.Unlock()
		return
	}
	var text bytes.Buffer
	text.WriteString(`{"n":` + strconv.FormatInt(line.n, 10))
	text.WriteString(`,"wall_unix_ms":` + strconv.FormatInt(line.wallUnixMs, 10))
	if line.dropped > 0 {
		text.WriteString(`,"dropped":` + strconv.FormatInt(line.dropped, 10))
	}
	withEvent := int64(text.Len() + len(`,"e":`) + len(line.event) + len("}\n"))
	if rec.sizeBytes+withEvent > format.MaxFileBytes-cutLineRoomBytes {
		rec.stopped = true
		text.WriteString(`,"cut":"` + format.CutFileLimit + "\"}\n")
	} else {
		text.WriteString(`,"e":` + line.event + "}\n")
	}
	rec.sizeBytes += int64(text.Len())
	rec.state.Unlock()
	if _, err := rec.file.Write(text.Bytes()); err != nil {
		rec.stop()
	}
}

func validEvent(formatVersion, event string) bool {
	if formatVersion != strconv.Itoa(format.FormatVersion) || len(event) > format.MaxLineBytes {
		return false
	}
	for i := 0; i < len(event); i++ {
		if event[i] == '\n' || event[i] == '\r' {
			return false
		}
	}
	return len(event) > 0 && event[0] == '{' && json.Valid([]byte(event))
}

func full(files []File) bool {
	count, sizeBytes := 0, int64(0)
	for _, file := range files {
		id, isRecording := strings.CutSuffix(file.Name, format.FileSuffix)
		if _, ok := format.ParseID(id); !isRecording || !ok {
			continue
		}
		count++
		sizeBytes += max(file.SizeBytes, format.MinFileAccountBytes)
	}
	return count >= format.MaxStoreFiles || sizeBytes >= format.MaxStoreBytes
}
