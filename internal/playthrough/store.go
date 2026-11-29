package playthrough

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/amterp/agentic-arma/internal/playthrough/format"
)

// Store is the directory the extension writes recordings into. The CLI reads
// it and is the only thing that removes from it.
type Store struct{ Dir string }

// OpenStore returns the store below Local AppData. It refuses a directory
// inside a git checkout: a recording is the user's own play and must not be
// where a commit could pick it up.
func OpenStore(localAppData string) (Store, error) {
	dir, err := filepath.Abs(format.StoreDir(localAppData))
	if err != nil {
		return Store{}, err
	}
	for parent := dir; ; parent = filepath.Dir(parent) {
		if _, err := os.Lstat(filepath.Join(parent, ".git")); err == nil {
			return Store{}, fmt.Errorf("the playthrough directory %s is inside the git checkout %s; a recording is never kept in a repository. Point Local AppData elsewhere", dir, parent)
		}
		if parent == filepath.Dir(parent) {
			return Store{Dir: dir}, nil
		}
	}
}

// Entry is one recording file, known by its name and size alone.
type Entry struct {
	ID        string
	StartedAt time.Time
	SizeBytes int64
}

// Entries lists the recordings, newest first. A directory that does not
// exist yet holds none.
func (s Store) Entries() ([]Entry, error) {
	files, err := os.ReadDir(s.Dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var entries []Entry
	for _, file := range files {
		id, isRecording := strings.CutSuffix(file.Name(), format.FileSuffix)
		start, ok := format.ParseID(id)
		if !isRecording || !ok || !file.Type().IsRegular() {
			continue
		}
		info, err := file.Info()
		if err != nil {
			continue
		}
		entries = append(entries, Entry{ID: id, StartedAt: start, SizeBytes: info.Size()})
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].ID > entries[j].ID })
	return entries, nil
}

// Usage is how full the store is, counted as the extension counts it.
type Usage struct {
	Dir        string `json:"dir"`
	Files      int    `json:"files"`
	Bytes      int64  `json:"bytes"`
	LimitFiles int    `json:"limit_files"`
	LimitBytes int64  `json:"limit_bytes"`
	// Full means the extension opens no new recording until some are removed.
	Full bool `json:"full"`
}

func (s Store) Usage(entries []Entry) Usage {
	usage := Usage{Dir: s.Dir, Files: len(entries), LimitFiles: format.MaxStoreFiles, LimitBytes: format.MaxStoreBytes}
	for _, entry := range entries {
		usage.Bytes += max(entry.SizeBytes, format.MinFileAccountBytes)
	}
	usage.Full = usage.Files >= usage.LimitFiles || usage.Bytes >= usage.LimitBytes
	return usage
}

func (s Store) path(id string) (string, error) {
	if _, ok := format.ParseID(id); !ok {
		return "", fmt.Errorf("%q is not a playthrough ID. List them with: aarma playthrough list", id)
	}
	return filepath.Join(s.Dir, id+format.FileSuffix), nil
}

// Open opens a recording's file for reading, whether or not the game is
// still writing it.
func (s Store) Open(id string) (*os.File, error) {
	path, err := s.path(id)
	if err != nil {
		return nil, err
	}
	return os.Open(path)
}

// Header reads a recording's first line and nothing more.
func (s Store) Header(id string) (Line, Event, error) {
	path, err := s.path(id)
	if err != nil {
		return Line{}, Event{}, err
	}
	file, err := os.Open(path)
	if err != nil {
		return Line{}, Event{}, err
	}
	defer file.Close()
	return ReadHeader(file)
}

// Read parses a whole recording.
func (s Store) Read(id string) (*Recording, error) {
	path, err := s.path(id)
	if err != nil {
		return nil, err
	}
	file, err := os.Open(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("no playthrough %s in %s. List them with: aarma playthrough list", id, s.Dir)
	}
	if err != nil {
		return nil, err
	}
	defer file.Close()
	return Read(file)
}

// HasFeedback reports whether a recording holds a feedback event. It scans
// the file's text and parses only the lines that could be one.
func (s Store) HasFeedback(id string) (bool, error) {
	path, err := s.path(id)
	if err != nil {
		return false, err
	}
	file, err := os.Open(path)
	if err != nil {
		return false, err
	}
	defer file.Close()
	reader := bufio.NewReaderSize(io.LimitReader(file, maxRecordingBytes), maxFramedLineBytes)
	// A file that is no recording holds no feedback and is not read through.
	// One in a format this reader does not know may hold some.
	if _, _, err := readHeader(reader); err != nil {
		var unsupported *UnsupportedFormatError
		if errors.As(err, &unsupported) {
			return false, err
		}
		return false, nil
	}
	word := []byte(`"` + string(KindFeedback) + `"`)
	for {
		text, _, err := readLine(reader)
		if bytes.Contains(text, word) {
			var line framed
			var event Event
			if json.Unmarshal(text, &line) == nil && json.Unmarshal(line.E, &event) == nil && event.K == KindFeedback {
				return true, nil
			}
		}
		if errors.Is(err, io.EOF) {
			return false, nil
		}
		if err != nil {
			return false, err
		}
	}
}

// Remove deletes one recording. On Windows it fails for a recording the game
// still has open.
func (s Store) Remove(id string) error {
	path, err := s.path(id)
	if err != nil {
		return err
	}
	return os.Remove(path)
}

// Where a recording came from, read from its open event.
const (
	// OriginBridgePreview is a preview a bridge request started, as every
	// `aarma test` and `aarma preview start` does.
	OriginBridgePreview = "bridge_preview"
	// OriginManualPreview is a preview someone started in the editor.
	OriginManualPreview = "manual_preview"
	// OriginPlayed is a mission played outside the editor.
	OriginPlayed = "played"
)

func Origin(open Event) string {
	switch {
	case open.InPreview != "true":
		return OriginPlayed
	case open.PreviewRequestID != "":
		return OriginBridgePreview
	}
	return OriginManualPreview
}
