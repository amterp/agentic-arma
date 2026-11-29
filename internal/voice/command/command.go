// Package command runs a text-to-speech program the user named in their own
// voice.json. It is how a user plugs in an engine aarma does not ship.
//
// The protocol: the program gets one JSON request on stdin, writes a WAV
// (16-bit PCM, mono) to the request's output_path, and exits 0. It runs with
// no shell, in a temporary directory that holds only that output file.
package command

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sync"
	"time"

	"github.com/amterp/agentic-arma/internal/localstate"
	"github.com/amterp/agentic-arma/internal/voice"
)

const (
	ConfigFile      = "voice.json"
	configMaxBytes  = 256 << 10
	outputFile      = "line.wav"
	MaxOutputBytes  = 32 << 20
	timeout         = 120 * time.Second
	protocolVersion = 1
)

// VoiceName is the rule for a voice name a user configures.
var VoiceName = regexp.MustCompile(`^[a-z0-9_-]{1,32}$`)

// Config is voice.json.
type Config struct {
	Version  int              `json:"version"`
	Backends map[string]Entry `json:"backends"`
}

// Entry is one configured program.
type Entry struct {
	Program string   `json:"program"`
	Args    []string `json:"args,omitempty"`
	// Revision is any text the user changes to make every line be spoken
	// again, for a change the program's own bytes do not show, such as a new
	// model file it loads.
	Revision string        `json:"revision,omitempty"`
	Voices   []voice.Voice `json:"voices"`
}

// Load reads voice.json from dir. A missing file is an empty config.
func Load(dir string) (Config, error) {
	var config Config
	root, err := os.OpenRoot(dir)
	if errors.Is(err, os.ErrNotExist) {
		return config, nil
	}
	if err != nil {
		return config, err
	}
	defer root.Close()
	err = localstate.ReadJSON(root, ConfigFile, configMaxBytes, &config)
	if errors.Is(err, os.ErrNotExist) {
		return Config{}, nil
	}
	if err != nil {
		return Config{}, fmt.Errorf("read %s: %w", filepath.Join(dir, ConfigFile), err)
	}
	return config, config.check()
}

func (c Config) check() error {
	if c.Version != 1 {
		return fmt.Errorf("%s has version %d; this aarma reads version 1", ConfigFile, c.Version)
	}
	for name, entry := range c.Backends {
		switch {
		case !voice.BackendName.MatchString(name):
			return fmt.Errorf("%s: the backend name %q must be 1-32 lowercase letters, digits, - or _", ConfigFile, name)
		case name == "kokoro":
			return fmt.Errorf("%s: the backend name kokoro is taken by the engine aarma voice fetch installs", ConfigFile)
		case !filepath.IsAbs(entry.Program):
			return fmt.Errorf("%s: backend %s: program must be an absolute path, not %q", ConfigFile, name, entry.Program)
		case len(entry.Voices) == 0:
			return fmt.Errorf("%s: backend %s lists no voices", ConfigFile, name)
		}
		seen := map[string]bool{}
		for _, v := range entry.Voices {
			if !VoiceName.MatchString(v.Name) || seen[v.Name] {
				return fmt.Errorf("%s: backend %s: the voice name %q must be unique and 1-32 lowercase letters, digits, - or _", ConfigFile, name, v.Name)
			}
			seen[v.Name] = true
		}
	}
	return nil
}

// Backends returns one backend per configured program.
func (c Config) NewBackends(runner voice.Runner) map[string]voice.Backend {
	backends := map[string]voice.Backend{}
	for name, entry := range c.Backends {
		backends[name] = &Backend{name: name, entry: entry, runner: runner}
	}
	return backends
}

// Backend runs one configured program.
type Backend struct {
	name   string
	entry  Entry
	runner voice.Runner

	idOnce sync.Once
	id     string
	idErr  error
}

func (b *Backend) Name() string { return b.name }

func (b *Backend) Voices() []voice.Voice { return slices.Clone(b.entry.Voices) }

// UnknownWords returns nothing: a configured program's lexicon is its own.
func (b *Backend) UnknownWords(voice.Request) ([]string, error) { return nil, nil }

// ID hashes everything that changes the program's output that aarma can see:
// the backend's name, the program's path and bytes, its arguments and the
// revision. The voice list is left out, so adding a voice keeps the cache.
func (b *Backend) ID() (string, error) {
	b.idOnce.Do(func() {
		file, err := b.openProgram()
		if err != nil {
			b.idErr = err
			return
		}
		defer file.Close()
		programHash := sha256.New()
		if _, err := io.Copy(programHash, file); err != nil {
			b.idErr = err
			return
		}
		envelope, _ := json.Marshal(struct {
			Name, Program, ProgramSHA256, Revision string
			Args                                   []string
		}{b.name, b.entry.Program, hex.EncodeToString(programHash.Sum(nil)), b.entry.Revision, b.entry.Args})
		sum := sha256.Sum256(envelope)
		b.id = "command/" + b.name + "/" + hex.EncodeToString(sum[:16])
	})
	return b.id, b.idErr
}

func (b *Backend) openProgram() (*os.File, error) {
	info, err := os.Stat(b.entry.Program)
	if err != nil {
		return nil, fmt.Errorf("backend %s: %w. Fix program in %s", b.name, err, ConfigFile)
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("backend %s: %s is not a regular file", b.name, b.entry.Program)
	}
	return os.Open(b.entry.Program)
}

type request struct {
	Version    int               `json:"version"`
	Text       string            `json:"text"`
	Voice      string            `json:"voice"`
	SpeedRatio float64           `json:"speed_ratio"`
	Style      string            `json:"style,omitempty"`
	Pronounce  map[string]string `json:"pronounce,omitempty"`
	OutputPath string            `json:"output_path"`
}

func (b *Backend) Synthesize(ctx context.Context, r voice.Request) (voice.Speech, error) {
	if !slices.ContainsFunc(b.entry.Voices, func(v voice.Voice) bool { return v.Name == r.Voice }) {
		return voice.Speech{}, fmt.Errorf("backend %s has no voice %q", b.name, r.Voice)
	}
	if _, err := b.ID(); err != nil {
		return voice.Speech{}, err
	}
	work, err := os.MkdirTemp("", "aarma-voice-")
	if err != nil {
		return voice.Speech{}, err
	}
	defer os.RemoveAll(work)
	stdin, err := json.Marshal(request{
		Version: protocolVersion, Text: r.Text, Voice: r.Voice, SpeedRatio: r.SpeedRatio,
		Style: r.Style, Pronounce: r.Pronounce, OutputPath: filepath.Join(work, outputFile),
	})
	if err != nil {
		return voice.Speech{}, err
	}
	if _, err := b.runner.Run(ctx, voice.Process{Program: b.entry.Program, Args: b.entry.Args, Dir: work, Stdin: stdin, Timeout: timeout}); err != nil {
		return voice.Speech{}, fmt.Errorf("backend %s: %w", b.name, err)
	}
	data, err := readOutput(work)
	if err != nil {
		return voice.Speech{}, fmt.Errorf("backend %s: %w", b.name, err)
	}
	speech, err := voice.DecodeWAV(data)
	if err != nil {
		return voice.Speech{}, fmt.Errorf("backend %s wrote a WAV aarma cannot use: %w. It must be 16-bit PCM, mono, 8000-96000 Hz", b.name, err)
	}
	return speech, nil
}

// readOutput reads the program's WAV through a root of the run's directory,
// so a link the program left there cannot point the read elsewhere.
func readOutput(work string) ([]byte, error) {
	root, err := os.OpenRoot(work)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	info, err := root.Lstat(outputFile)
	if err != nil {
		return nil, fmt.Errorf("the program exited 0 but wrote no WAV to output_path")
	}
	if !info.Mode().IsRegular() || info.Size() > MaxOutputBytes {
		return nil, fmt.Errorf("output_path must be a regular file of at most %d bytes", MaxOutputBytes)
	}
	file, err := root.Open(outputFile)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	return io.ReadAll(io.LimitReader(file, MaxOutputBytes))
}
