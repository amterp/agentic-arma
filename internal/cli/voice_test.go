package cli_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/amterp/agentic-arma/internal/cli"
	"github.com/amterp/agentic-arma/internal/voice"
	"github.com/amterp/agentic-arma/internal/voice/fetch"
	snap "github.com/amterp/go-snap"
)

func TestVoice(t *testing.T) {
	t.Setenv("RA_COLOR", "never")
	suite := snap.Suite{
		Inputs: []snap.Input{{Name: "CONFIG"}, {Name: "DIALOGUE"}, {Name: "SETUP"}},
		Actions: []snap.Action{
			{Name: "LIST", Args: -1}, {Name: "SAY", Args: -1, HasBody: true}, {Name: "BUILD", Args: -1},
			{Name: "FETCH", Args: 0}, {Name: "RUN", Args: -1},
		},
		Outputs: []snap.Output{
			{Name: "STDOUT", PerStep: true}, {Name: "STDERR", PerStep: true}, {Name: "EXIT", PerStep: true, Int: true},
			{Name: "ENGINE_RUNS", PerStep: true, Int: true}, {Name: "STAGING"},
		},
		Run: runVoiceCase,
	}
	snap.Run(t, "testdata/voice", &suite)
}

// toneEngine plays a configured TTS program: it reads the request on stdin
// and writes a 16 kHz tone, a tenth of a second per word, to output_path.
type toneEngine struct{ runs int }

func (e *toneEngine) Run(_ context.Context, p voice.Process) ([]byte, error) {
	e.runs++
	var request struct {
		Text       string `json:"text"`
		OutputPath string `json:"output_path"`
	}
	if err := json.Unmarshal(p.Stdin, &request); err != nil {
		return nil, err
	}
	if strings.Contains(request.Text, "crash") {
		return []byte("model failed\n"), errors.New(p.Program + " exited with code 1: model failed")
	}
	samples := 1600 * len(strings.Fields(request.Text))
	data, err := voice.EncodeWAV(voice.Speech{PCM: make([]int16, samples), SampleRateHz: 16000})
	if err != nil {
		return nil, err
	}
	return nil, os.WriteFile(request.OutputPath, data, 0o600)
}

// refuseHTTP fails every request, so a case shows when a fetch would have
// downloaded.
type refuseHTTP struct{ status int }

func (h refuseHTTP) Do(r *http.Request) (*http.Response, error) {
	if h.status != 0 {
		return &http.Response{StatusCode: h.status, Status: fmt.Sprintf("%d %s", h.status, http.StatusText(h.status)), Body: io.NopCloser(strings.NewReader(""))}, nil
	}
	return nil, errors.New("the test allows no download")
}

func runVoiceCase(t *testing.T, c *snap.Case) {
	root := t.TempDir()
	local, cache, work := filepath.Join(root, "local"), filepath.Join(root, "cache"), filepath.Join(root, "work")
	for _, dir := range []string{filepath.Join(local, "aarma"), cache, work} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	program := filepath.Join(work, "mytts.exe")
	if err := os.WriteFile(program, []byte("program v1"), 0o700); err != nil {
		t.Fatal(err)
	}
	if c.Has("CONFIG") {
		quoted, _ := json.Marshal(program)
		config := strings.ReplaceAll(c.Text("CONFIG"), `"<PROGRAM>"`, string(quoted))
		if err := os.WriteFile(filepath.Join(local, "aarma", "voice.json"), []byte(config), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	dialogue := filepath.Join(work, "m01.yaml")
	if c.Has("DIALOGUE") {
		if err := os.WriteFile(dialogue, []byte(c.Text("DIALOGUE")), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	var httpClient fetch.Downloader = refuseHTTP{}
	switch setup := c.Text("SETUP"); setup {
	case "":
	case "kokoro installed":
		store, err := fetch.OpenStore(cache)
		if err != nil {
			t.Fatal(err)
		}
		engine, _ := fetch.Engine()
		for _, asset := range []fetch.Asset{engine, fetch.Model} {
			probe := filepath.Join(store.Path(asset), filepath.FromSlash(asset.Probe))
			if err := os.MkdirAll(filepath.Dir(probe), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(probe, []byte("x"), 0o600); err != nil {
				t.Fatal(err)
			}
		}
	case "release missing":
		httpClient = refuseHTTP{status: http.StatusNotFound}
	default:
		t.Fatalf("unknown SETUP %q", setup)
	}
	engine := &toneEngine{}
	deps := cli.Dependencies{
		AppData:     func() (string, error) { return local, nil },
		CacheDir:    func() (string, error) { return cache, nil },
		VoiceHTTP:   httpClient,
		VoiceRunner: engine,
	}
	staging := filepath.Join(work, "staging")
	out := filepath.Join(work, "line.wav")
	// The engine pin differs by OS, so its fields are placeholders.
	pin, _ := fetch.Engine()
	clean := func(text string) string {
		for _, replace := range [][2]string{
			{jsonPath(root), "<ROOT>"}, {root, "<ROOT>"},
			{pin.URL, "<ENGINE_URL>"}, {pin.SHA256, "<ENGINE_SHA256>"}, {pin.SHA256[:12], "<ENGINE_SHA256_12>"},
			{fmt.Sprintf(`"size_bytes":%d`, pin.SizeBytes), `"size_bytes":<ENGINE_BYTES>`},
			{fmt.Sprintf("(%.0f MB)", float64(pin.SizeBytes)/1e6), "(<ENGINE_MB> MB)"},
		} {
			text = strings.ReplaceAll(text, replace[0], replace[1])
		}
		return strings.ReplaceAll(strings.ReplaceAll(text, `\\`, "/"), `\`, "/")
	}
	for _, step := range c.Steps() {
		var args []string
		switch step.Name {
		case "LIST":
			args = append([]string{"voice", "list"}, step.Args...)
		case "SAY":
			args = append([]string{"voice", "say", step.Args[0], strings.TrimSpace(step.Body), "--out", out}, step.Args[1:]...)
		case "BUILD":
			args = append([]string{"voice", "build", dialogue, staging}, step.Args...)
		case "FETCH":
			args = []string{"voice", "fetch"}
		case "RUN":
			args = step.Args
		}
		before := engine.runs
		var stdout, stderr bytes.Buffer
		code := cli.Run(t.Context(), args, &stdout, &stderr, deps)
		step.Out("STDOUT", clean(stdout.String()))
		step.Out("STDERR", clean(stderr.String()))
		step.OutInt("EXIT", code)
		step.OutInt("ENGINE_RUNS", engine.runs-before)
	}
	c.Out("STAGING", listTree(t, staging))
}

func listTree(t *testing.T, dir string) string {
	t.Helper()
	var lines []string
	err := filepath.WalkDir(dir, func(path string, entry os.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		relative, _ := filepath.Rel(dir, path)
		lines = append(lines, fmt.Sprintf("%s %d", filepath.ToSlash(relative), info.Size()))
		return nil
	})
	if errors.Is(err, os.ErrNotExist) {
		return "<absent>"
	}
	if err != nil {
		t.Fatal(err)
	}
	slices.Sort(lines)
	return strings.Join(lines, "\n")
}
