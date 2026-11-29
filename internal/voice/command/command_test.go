package command

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/amterp/agentic-arma/internal/voice"
)

// When AARMA_TEST_TTS is set, the test binary is the TTS program: it reads a
// request on stdin and does what the variable names.
func TestMain(m *testing.M) {
	if mode := os.Getenv("AARMA_TEST_TTS"); mode != "" {
		os.Exit(fakeProgram(mode))
	}
	os.Exit(m.Run())
}

func fakeProgram(mode string) int {
	var r request
	if err := json.NewDecoder(os.Stdin).Decode(&r); err != nil {
		fmt.Fprintln(os.Stderr, "bad request:", err)
		return 2
	}
	switch mode {
	case "tone":
		speech := voice.Speech{PCM: make([]int16, 1600), SampleRateHz: 16000}
		data, _ := voice.EncodeWAV(speech)
		os.WriteFile(r.OutputPath, data, 0o600)
	case "echo-request":
		data, _ := json.Marshal(r)
		os.WriteFile(filepath.Join(filepath.Dir(r.OutputPath), "request.json"), data, 0o600)
		speech := voice.Speech{PCM: make([]int16, 1600), SampleRateHz: 16000}
		wav, _ := voice.EncodeWAV(speech)
		os.WriteFile(r.OutputPath, wav, 0o600)
		os.WriteFile(os.Getenv("AARMA_TEST_TTS_COPY"), data, 0o600)
	case "fail":
		fmt.Fprintln(os.Stderr, "model file missing")
		return 3
	case "stereo":
		data, _ := voice.EncodeWAV(voice.Speech{PCM: make([]int16, 1600), SampleRateHz: 16000})
		binary.LittleEndian.PutUint16(data[22:], 2)
		os.WriteFile(r.OutputPath, data, 0o600)
	case "silent":
	}
	return 0
}

func backend(t *testing.T, mode string) *Backend {
	t.Helper()
	t.Setenv("AARMA_TEST_TTS", mode)
	program, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	entry := Entry{Program: program, Voices: []voice.Voice{{Name: "sergeant", Language: "en", Gender: "male", License: "test"}}}
	return Config{Version: 1, Backends: map[string]Entry{"mytts": entry}}.NewBackends(voice.ExecRunner{})["mytts"].(*Backend)
}

func TestSynthesizeSendsTheRequestAndReadsTheWAV(t *testing.T) {
	b := backend(t, "echo-request")
	copyPath := filepath.Join(t.TempDir(), "request.json")
	t.Setenv("AARMA_TEST_TTS_COPY", copyPath)
	speech, err := b.Synthesize(context.Background(), voice.Request{Text: "-move up", Voice: "sergeant", SpeedRatio: 1.1, Style: "shouted", Pronounce: map[string]string{"up": "ʌp"}})
	if err != nil {
		t.Fatal(err)
	}
	if speech.SampleRateHz != 16000 || len(speech.PCM) != 1600 {
		t.Errorf("speech = %d Hz, %d samples", speech.SampleRateHz, len(speech.PCM))
	}
	data, err := os.ReadFile(copyPath)
	if err != nil {
		t.Fatal(err)
	}
	var got request
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatal(err)
	}
	if got.Version != 1 || got.Text != "-move up" || got.Voice != "sergeant" || got.SpeedRatio != 1.1 || got.Style != "shouted" || got.Pronounce["up"] != "ʌp" || filepath.Base(got.OutputPath) != outputFile {
		t.Errorf("request = %+v", got)
	}
	if _, err := os.Stat(filepath.Dir(got.OutputPath)); !os.IsNotExist(err) {
		t.Errorf("the run's directory was left behind: %v", err)
	}
}

func TestSynthesizeRefusesBadRuns(t *testing.T) {
	cases := map[string]string{
		"fail":   "exited with code 3: model file missing",
		"silent": "wrote no WAV",
		"stereo": "cannot use",
	}
	for mode, want := range cases {
		_, err := backend(t, mode).Synthesize(context.Background(), voice.Request{Text: "x", Voice: "sergeant", SpeedRatio: 1})
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: err = %v, want %q", mode, err, want)
		}
	}
	if _, err := backend(t, "tone").Synthesize(context.Background(), voice.Request{Text: "x", Voice: "private"}); err == nil {
		t.Error("a voice the config does not list was accepted")
	}
}

func TestIDChangesWithWhatChangesTheOutput(t *testing.T) {
	b := backend(t, "tone")
	base, err := b.ID()
	if err != nil {
		t.Fatal(err)
	}
	ids := map[string]string{}
	for name, change := range map[string]func(*Entry){
		"args":     func(e *Entry) { e.Args = []string{"--fast"} },
		"revision": func(e *Entry) { e.Revision = "model 2" },
	} {
		entry := b.entry
		change(&entry)
		changed := &Backend{name: b.name, entry: entry}
		ids[name], _ = changed.ID()
		if ids[name] == base {
			t.Errorf("changing %s kept the ID", name)
		}
	}
	more := b.entry
	more.Voices = append(more.Voices, voice.Voice{Name: "medic"})
	if id, _ := (&Backend{name: b.name, entry: more}).ID(); id != base {
		t.Error("adding a voice changed the ID, so every line would be spoken again")
	}
}

func TestLoad(t *testing.T) {
	dir := t.TempDir()
	if config, err := Load(dir); err != nil || len(config.Backends) != 0 {
		t.Errorf("a missing file: %+v, %v", config, err)
	}
	program := filepath.Join(dir, "tts")
	quoted, _ := json.Marshal(program)
	cases := map[string]string{
		`{"version":1,"backends":{"mytts":{"program":` + string(quoted) + `,"voices":[{"name":"sergeant"}]}}}`: "",
		`{"version":2,"backends":{}}`: "version 2",
		`{"version":1,"backends":{"kokoro":{"program":` + string(quoted) + `,"voices":[{"name":"a"}]}}}`:  "taken",
		`{"version":1,"backends":{"MyTTS":{"program":` + string(quoted) + `,"voices":[{"name":"a"}]}}}`:   "backend name",
		`{"version":1,"backends":{"mytts":{"program":"tts.exe","voices":[{"name":"a"}]}}}`:                "absolute path",
		`{"version":1,"backends":{"mytts":{"program":` + string(quoted) + `,"voices":[]}}}`:               "no voices",
		`{"version":1,"backends":{"mytts":{"program":` + string(quoted) + `,"voices":[{"name":"A b"}]}}}`: "voice name",
		`{"version":1,"backends":{},"shell":"sh -c"}`:                                                     "unknown field",
	}
	for body, want := range cases {
		if err := os.WriteFile(filepath.Join(dir, ConfigFile), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		_, err := Load(dir)
		if want == "" && err != nil || want != "" && (err == nil || !strings.Contains(err.Error(), want)) {
			t.Errorf("%s: err = %v, want %q", body, err, want)
		}
	}
}
