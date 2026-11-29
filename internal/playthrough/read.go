package playthrough

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
)

// maxRecordingBytes bounds how much of a file is read. The extension stops a
// file at MaxFileBytes, so anything longer was not written by it.
const maxRecordingBytes = MaxFileBytes + maxFramedLineBytes

// maxFramedLineBytes bounds one line as the extension frames it: the addon's
// text plus the frame's own fields.
const maxFramedLineBytes = MaxLineBytes + 512

// Record is one line after the first: the frame and the addon's event.
type Record struct {
	Line
	Event Event
	// FileLine is the 1-based number of the file's line this record came
	// from, the number a bad line is reported by.
	FileLine int
	// UnknownKind is set when this reader does not know the event's kind.
	// The line is kept so its place and time still show.
	UnknownKind bool
}

// BadLine is a line the reader could not use.
type BadLine struct {
	Number int    `json:"line"`
	Reason string `json:"reason"`
}

// Problems says where a recording is not whole. A recording with none parsed
// cleanly from its first line to its last.
type Problems struct {
	// MissingLines counts gaps in the line numbers.
	MissingLines int64 `json:"missing_lines,omitempty"`
	// Dropped counts lines the extension says it dropped because its writer
	// fell behind. They are among MissingLines.
	Dropped int64 `json:"dropped,omitempty"`
	// Cut is set when the extension stopped the file at its size limit.
	Cut string `json:"cut,omitempty"`
	// OverSizeLimit is set when the file is longer than any the extension
	// writes; the reader stopped at that length.
	OverSizeLimit bool `json:"over_size_limit,omitempty"`
	// IncompleteLastLine is set when the file ends in a partial line, as a
	// crash or a recording still being written leaves.
	IncompleteLastLine bool      `json:"incomplete_last_line,omitempty"`
	BadLines           []BadLine `json:"bad_lines,omitempty"`
	BadLinesOmitted    int       `json:"bad_lines_omitted,omitempty"`
	// UnknownKindLines counts lines whose kind this reader does not know.
	// The kinds' names are the recording's own text and are shown only on
	// the timeline, with the rest of what the game wrote.
	UnknownKindLines int `json:"unknown_kind_lines,omitempty"`
}

// None reports whether the recording parsed without any problem.
func (p Problems) None() bool {
	return p.MissingLines == 0 && p.Dropped == 0 && p.Cut == "" && !p.IncompleteLastLine && !p.OverSizeLimit &&
		len(p.BadLines) == 0 && p.BadLinesOmitted == 0 && p.UnknownKindLines == 0
}

// Recording is a parsed recording file.
type Recording struct {
	Header   Line
	Open     Event
	Records  []Record
	Problems Problems
}

// UnsupportedFormatError means the file's first line names a format this
// reader does not know. Nothing else in the file was read.
type UnsupportedFormatError struct{ Format int }

func (e *UnsupportedFormatError) Error() string {
	return fmt.Sprintf("the recording has format %d and this aarma reads format %d. Read it with the aarma version that matches the addon that recorded it", e.Format, FormatVersion)
}

// ErrNotRecording means the file does not begin with a recording's first line.
var ErrNotRecording = errors.New("the file does not begin with a playthrough recording's first line")

type framed struct {
	Line
	E json.RawMessage `json:"e"`
}

// ReadHeader parses only the first line: the extension's frame and the
// addon's open event.
func ReadHeader(r io.Reader) (Line, Event, error) {
	return readHeader(bufio.NewReaderSize(r, maxFramedLineBytes))
}

// readHeader reads the first line. A first line longer than any the
// extension writes ends the read there, so a large file that is no
// recording is not read through in search of its first line break.
func readHeader(reader *bufio.Reader) (Line, Event, error) {
	text, err := reader.ReadSlice('\n')
	if errors.Is(err, bufio.ErrBufferFull) || len(text) == 0 {
		return Line{}, Event{}, ErrNotRecording
	}
	return parseHeader(bytes.TrimRight(text, "\r\n"))
}

func parseHeader(text []byte) (Line, Event, error) {
	var first framed
	if json.Unmarshal(text, &first) != nil || first.N != 0 || first.Format == 0 {
		return Line{}, Event{}, ErrNotRecording
	}
	if first.Format != FormatVersion {
		return Line{}, Event{}, &UnsupportedFormatError{Format: first.Format}
	}
	var open Event
	if json.Unmarshal(first.E, &open) != nil || open.K != KindOpen {
		return Line{}, Event{}, ErrNotRecording
	}
	return first.Line, open, nil
}

// Read parses a whole recording. It fails only when the file is not a
// recording of a format it knows; anything wrong after the first line is
// reported in Problems and the rest is still read.
func Read(r io.Reader) (*Recording, error) {
	limited := &io.LimitedReader{R: r, N: maxRecordingBytes}
	reader := bufio.NewReaderSize(limited, maxFramedLineBytes)
	header, open, err := readHeader(reader)
	if err != nil {
		return nil, err
	}
	rec := &Recording{Header: header, Open: open}
	if missing := requiredMissing(open); missing != "" {
		rec.bad(1, "the open event has no "+missing)
	}
	last := int64(0)
	for number := 2; ; number++ {
		text, complete, err := readLine(reader)
		if len(text) == 0 && err != nil {
			break
		}
		var line framed
		if json.Unmarshal(text, &line) != nil {
			if !complete {
				rec.Problems.IncompleteLastLine = true
				break
			}
			rec.bad(number, "the line is not a JSON object")
			continue
		}
		if line.N > last+1 {
			rec.Problems.MissingLines += line.N - last - 1
		}
		if line.N > last {
			last = line.N
		}
		rec.Problems.Dropped += line.Dropped
		if line.Cut != "" {
			rec.Problems.Cut = line.Cut
			continue
		}
		var event Event
		if json.Unmarshal(line.E, &event) != nil || event.K == "" {
			rec.bad(number, "the event is not an object with a kind")
			continue
		}
		spec, known := Kinds[event.K]
		if !known {
			rec.Problems.UnknownKindLines++
			rec.Records = append(rec.Records, Record{Line: line.Line, Event: event, FileLine: number, UnknownKind: true})
			continue
		}
		if missing := requiredMissing(event); missing != "" {
			rec.bad(number, fmt.Sprintf("a %s event has no %s", event.K, missing))
			continue
		}
		if reason := badRows(event, spec); reason != "" {
			rec.bad(number, reason)
			continue
		}
		rec.Records = append(rec.Records, Record{Line: line.Line, Event: event, FileLine: number})
		if err != nil {
			break
		}
	}
	rec.Problems.OverSizeLimit = limited.N <= 0
	return rec, nil
}

const maxBadLines = 20

func (r *Recording) bad(number int, reason string) {
	if len(r.Problems.BadLines) >= maxBadLines {
		r.Problems.BadLinesOmitted++
		return
	}
	r.Problems.BadLines = append(r.Problems.BadLines, BadLine{Number: number, Reason: reason})
}

func requiredMissing(event Event) string {
	for _, name := range Kinds[event.K].Required {
		if !event.Has(name) {
			return name
		}
	}
	return ""
}

func badRows(event Event, spec KindSpec) string {
	for _, row := range event.Rows {
		if len(row) != len(spec.Columns) {
			return fmt.Sprintf("a %s row has %d cells, not %d", event.K, len(row), len(spec.Columns))
		}
	}
	return ""
}

// readLine returns one line without its line break, and whether a line break
// ended it. A line longer than the reader's buffer is returned cut, which the
// caller then fails to parse.
func readLine(reader *bufio.Reader) (text []byte, complete bool, err error) {
	text, err = reader.ReadSlice('\n')
	if errors.Is(err, bufio.ErrBufferFull) {
		for errors.Is(err, bufio.ErrBufferFull) {
			_, err = reader.ReadSlice('\n')
		}
		return []byte("too long"), err == nil, err
	}
	complete = err == nil
	return bytes.TrimRight(text, "\r\n"), complete, err
}
