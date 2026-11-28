package notes

import (
	"bytes"
	"embed"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/amterp/agentic-arma/internal/bridge/protocol"
)

const MaxScriptBytes = 4096

//go:embed data/*.json
var authored embed.FS

var noteID = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)
var gameVersion = regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+$`)

type Note struct {
	Version     int    `json:"version"`
	ID          string `json:"id"`
	Claim       string `json:"claim"`
	GameVersion string `json:"game_version"`
	CheckedOn   string `json:"checked_on"`
	Source      string `json:"source,omitempty"`
	Probe       *Probe `json:"probe,omitempty"`
}

type Probe struct {
	Modes  []protocol.Mode `json:"modes"`
	Script string          `json:"script"`
	Expect Expected        `json:"expect"`
}

type Expected struct {
	Outcome      string  `json:"outcome"`
	ScriptErrors string  `json:"script_errors"`
	SQFType      string  `json:"sqf_type"`
	Value        *string `json:"value"`
}

func All() ([]Note, error) {
	files, err := fs.ReadDir(authored, "data")
	if err != nil {
		return nil, err
	}
	result := make([]Note, 0, len(files))
	for _, file := range files {
		raw, err := authored.ReadFile("data/" + file.Name())
		if err != nil {
			return nil, err
		}
		var note Note
		decoder := json.NewDecoder(bytes.NewReader(raw))
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&note); err != nil {
			return nil, fmt.Errorf("read authored note %q: %w", file.Name(), err)
		}
		if decoder.Decode(new(any)) != io.EOF {
			return nil, fmt.Errorf("unexpected data after authored note %q", file.Name())
		}
		if err := note.validate(file.Name()); err != nil {
			return nil, fmt.Errorf("invalid authored note %q: %w", file.Name(), err)
		}
		result = append(result, note)
	}
	return result, nil
}

func (n Note) validate(file string) error {
	if n.Version != 1 || !noteID.MatchString(n.ID) || file != n.ID+".json" {
		return fmt.Errorf("need format version 1 and a stable ID matching the file name")
	}
	if strings.TrimSpace(n.Claim) == "" || !gameVersion.MatchString(n.GameVersion) {
		return fmt.Errorf("need a claim and its checked game version")
	}
	if _, err := time.Parse(time.DateOnly, n.CheckedOn); err != nil {
		return fmt.Errorf("invalid checked date: %w", err)
	}
	if n.Probe == nil {
		if strings.TrimSpace(n.Source) == "" {
			return fmt.Errorf("need a probe or a source")
		}
		return nil
	}
	p := n.Probe
	if len(p.Modes) == 0 || slices.ContainsFunc(p.Modes, func(mode protocol.Mode) bool { return !mode.Supported() }) {
		return fmt.Errorf("probe needs one or more supported game modes")
	}
	if len(p.Script) > MaxScriptBytes || strings.TrimSpace(p.Script) == "" ||
		strings.ContainsRune(p.Script, 0) || !utf8.ValidString(p.Script) {
		return fmt.Errorf("probe needs short, nonempty SQF")
	}
	expect := p.Expect
	if expect.Outcome != protocol.Completed ||
		(expect.ScriptErrors != protocol.NoErrorsObserved && expect.ScriptErrors != protocol.ErrorsObserved) ||
		expect.SQFType == "" || expect.SQFType == "nil" || expect.Value == nil {
		return fmt.Errorf("probe needs a complete, non-nil expected result and explicit script error state")
	}
	return nil
}

func Search(all []Note, query string) []Note {
	query = strings.ToLower(query)
	matches := []Note{}
	for _, note := range all {
		if strings.Contains(note.ID, query) || strings.Contains(strings.ToLower(note.Claim), query) {
			matches = append(matches, note)
		}
	}
	return matches
}
