// Package kokoro speaks lines with the Kokoro model through sherpa-onnx's
// offline text-to-speech program, both installed by `aarma voice fetch`.
package kokoro

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/amterp/agentic-arma/internal/voice"
	"github.com/amterp/agentic-arma/internal/voice/fetch"
)

const (
	threads = 4
	timeout = 120 * time.Second
	license = "Apache-2.0"
)

// speakers are the model's English voices with their speaker IDs, in the
// order of the model's speaker table (read from the pinned model's metadata).
var speakers = []string{
	"af_alloy", "af_aoede", "af_bella", "af_heart", "af_jessica", "af_kore", "af_nicole", "af_nova", "af_river", "af_sarah", "af_sky",
	"am_adam", "am_echo", "am_eric", "am_fenrir", "am_liam", "am_michael", "am_onyx", "am_puck", "am_santa",
	"bf_alice", "bf_emma", "bf_isabella", "bf_lily", "bm_daniel", "bm_fable", "bm_george", "bm_lewis",
}

// Backend runs the installed engine on the installed model.
type Backend struct {
	Engine string // the engine's install directory
	Model  string // the model's install directory
	Work   string // a directory for each run's files, beside the model
	Runner voice.Runner

	load     sync.Once
	loadErr  error
	lexicons map[string]map[string]bool // lexicon file name -> words
	tokens   map[rune]bool
}

// New returns the backend for the installed pins, or an error saying to run
// `aarma voice fetch` when they are not installed.
func New(store fetch.Store, runner voice.Runner) (*Backend, error) {
	engine, ok := fetch.Engine()
	if !ok {
		return nil, fmt.Errorf("no sherpa-onnx build is pinned for %s/%s", runtime.GOOS, runtime.GOARCH)
	}
	if !store.Installed(engine) || !store.Installed(fetch.Model) {
		return nil, errors.New("the Kokoro engine and model are not installed. Ask the user to run `aarma voice fetch`, which downloads about 165 MB on Linux and 390 MB on Windows")
	}
	return &Backend{Engine: store.Path(engine), Model: store.Path(fetch.Model), Work: store.Dir, Runner: runner}, nil
}

func (b *Backend) Name() string { return "kokoro" }

func (b *Backend) ID() (string, error) {
	return "kokoro/sherpa-onnx-" + fetch.EngineVersion + "/" + fetch.ModelVersion, nil
}

func (b *Backend) Voices() []voice.Voice {
	voices := make([]voice.Voice, len(speakers))
	for i, name := range speakers {
		language, gender := "en-US", "female"
		if name[0] == 'b' {
			language = "en-GB"
		}
		if name[1] == 'm' {
			gender = "male"
		}
		voices[i] = voice.Voice{Name: name, Language: language, Gender: gender, License: license}
	}
	return voices
}

func lexiconFor(voiceName string) string {
	if strings.HasPrefix(voiceName, "b") {
		return "lexicon-gb-en.txt"
	}
	return "lexicon-us-en.txt"
}

// UnknownWords lists the line's words that are neither in the voice's
// lexicon nor given a pronunciation. sherpa-onnx would skip each such word
// silently, so the line is refused instead.
func (b *Backend) UnknownWords(r voice.Request) ([]string, error) {
	if err := b.loadLexicons(); err != nil {
		return nil, err
	}
	if _, err := b.phonemeLines(r.Pronounce); err != nil {
		return nil, err
	}
	words := b.lexicons[lexiconFor(r.Voice)]
	var unknown []string
	for _, word := range voice.Words(r.Text) {
		if !words[word] && r.Pronounce[word] == "" && !slices.Contains(unknown, word) {
			unknown = append(unknown, word)
		}
	}
	return unknown, nil
}

// phonemeLines writes a pronunciation map as lexicon lines. A phoneme group
// such as "ˈɑ" is split into its characters, each of which must be one of
// the model's tokens.
func (b *Backend) phonemeLines(pronounce map[string]string) ([]string, error) {
	words := make([]string, 0, len(pronounce))
	for word := range pronounce {
		words = append(words, word)
	}
	slices.Sort(words)
	lines := make([]string, 0, len(words))
	for _, word := range words {
		var symbols []string
		for _, group := range strings.Fields(pronounce[word]) {
			for _, symbol := range group {
				if !b.tokens[symbol] {
					return nil, fmt.Errorf("the pronunciation of %q uses %q, which is not a Kokoro phoneme; the model's tokens.txt lists them", word, string(symbol))
				}
				symbols = append(symbols, string(symbol))
			}
		}
		lines = append(lines, word+" "+strings.Join(symbols, " "))
	}
	return lines, nil
}

func (b *Backend) loadLexicons() error {
	b.load.Do(func() {
		b.lexicons = map[string]map[string]bool{}
		for _, name := range []string{"lexicon-us-en.txt", "lexicon-gb-en.txt"} {
			words, err := readWords(filepath.Join(b.Model, name))
			if err != nil {
				b.loadErr = err
				return
			}
			b.lexicons[name] = words
		}
		b.tokens, b.loadErr = readTokens(filepath.Join(b.Model, "tokens.txt"))
	})
	return b.loadErr
}

func readWords(path string) (map[string]bool, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("read the Kokoro lexicon: %w", err)
	}
	defer file.Close()
	words := map[string]bool{}
	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		if word, _, ok := strings.Cut(scanner.Text(), " "); ok {
			words[word] = true
		}
	}
	return words, scanner.Err()
}

// readTokens reads tokens.txt, one "<symbol> <id>" per line, where the symbol
// may itself be a space.
func readTokens(path string) (map[rune]bool, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read the Kokoro tokens: %w", err)
	}
	tokens := map[rune]bool{}
	for _, line := range strings.Split(string(data), "\n") {
		cut := strings.LastIndexByte(line, ' ')
		if cut <= 0 {
			continue
		}
		if _, err := strconv.Atoi(strings.TrimSpace(line[cut+1:])); err != nil {
			continue
		}
		if symbol := line[:cut]; utf8.RuneCountInString(symbol) == 1 {
			r, _ := utf8.DecodeRuneInString(symbol)
			tokens[r] = true
		}
	}
	return tokens, nil
}

// Synthesize runs the engine once. It runs in the model's directory and names
// every file by a path relative to it: the engine splits its lexicon list on
// commas, and a Windows profile path may hold one.
func (b *Backend) Synthesize(ctx context.Context, r voice.Request) (voice.Speech, error) {
	sid := slices.Index(speakers, r.Voice)
	if sid < 0 {
		return voice.Speech{}, fmt.Errorf("kokoro has no voice %q", r.Voice)
	}
	if err := b.loadLexicons(); err != nil {
		return voice.Speech{}, err
	}
	extra, err := b.phonemeLines(r.Pronounce)
	if err != nil {
		return voice.Speech{}, err
	}
	work, err := os.MkdirTemp(b.Work, "work-")
	if err != nil {
		return voice.Speech{}, err
	}
	defer os.RemoveAll(work)
	relative, err := filepath.Rel(b.Model, work)
	if err != nil {
		return voice.Speech{}, err
	}
	lexicon := lexiconFor(r.Voice)
	if len(extra) > 0 {
		if err := os.WriteFile(filepath.Join(work, "extra.txt"), []byte(strings.Join(extra, "\n")+"\n"), 0o600); err != nil {
			return voice.Speech{}, err
		}
		lexicon += "," + filepath.Join(relative, "extra.txt")
	}
	speed := r.SpeedRatio
	if speed <= 0 {
		speed = 1
	}
	output := filepath.Join(relative, "line.wav")
	stderr, err := b.Runner.Run(ctx, voice.Process{
		Program: b.program(),
		Dir:     b.Model,
		Timeout: timeout,
		Args: []string{
			"--kokoro-model=model.int8.onnx",
			"--kokoro-voices=voices.bin",
			"--kokoro-tokens=tokens.txt",
			"--kokoro-lexicon=" + lexicon,
			"--num-threads=" + strconv.Itoa(threads),
			"--sid=" + strconv.Itoa(sid),
			"--kokoro-length-scale=" + strconv.FormatFloat(1/speed, 'f', 4, 64),
			"--output-filename=" + output,
			// Text that starts with a dash would otherwise be read as an option.
			"--", r.Text,
		},
	})
	if err != nil {
		return voice.Speech{}, err
	}
	if skipped := skippedWords(stderr); len(skipped) > 0 {
		return voice.Speech{}, fmt.Errorf("sherpa-onnx skipped %s, which its lexicon lacks; add a pronunciation for each", strings.Join(skipped, ", "))
	}
	data, err := os.ReadFile(filepath.Join(work, "line.wav"))
	if err != nil {
		return voice.Speech{}, fmt.Errorf("sherpa-onnx wrote no audio: %w", err)
	}
	return voice.DecodeWAV(data)
}

func (b *Backend) program() string {
	name := "sherpa-onnx-offline-tts"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	return filepath.Join(b.Engine, "bin", name)
}

// skippedWords reads sherpa-onnx's "OOV word skipped: 'word'" lines, the
// check behind UnknownWords for a word the two disagree on.
func skippedWords(stderr []byte) []string {
	var words []string
	for _, line := range strings.Split(string(stderr), "\n") {
		if _, rest, ok := strings.Cut(line, "OOV word skipped: "); ok {
			words = append(words, strings.TrimSpace(rest))
		}
	}
	return words
}
