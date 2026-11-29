package kokoro

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/amterp/agentic-arma/internal/voice"
)

// fakeEngine records each run and writes a short tone where the engine would
// write its WAV, plus whatever stderr the test gives it.
type fakeEngine struct {
	runs   []voice.Process
	stderr string
}

func (f *fakeEngine) Run(_ context.Context, p voice.Process) ([]byte, error) {
	f.runs = append(f.runs, p)
	for _, arg := range p.Args {
		if output, ok := strings.CutPrefix(arg, "--output-filename="); ok {
			speech := voice.Speech{PCM: make([]int16, 2400), SampleRateHz: 24000}
			data, err := voice.EncodeWAV(speech)
			if err != nil {
				return nil, err
			}
			if err := os.WriteFile(filepath.Join(p.Dir, output), data, 0o600); err != nil {
				return nil, err
			}
		}
	}
	return []byte(f.stderr), nil
}

func backend(t *testing.T, engine *fakeEngine) *Backend {
	t.Helper()
	store := t.TempDir()
	model := filepath.Join(store, "kokoro")
	if err := os.Mkdir(model, 0o700); err != nil {
		t.Fatal(err)
	}
	files := map[string]string{
		"lexicon-us-en.txt": "contact k ˈ ɑ n t æ k t\nleft l ˈ ɛ f t\n",
		"lexicon-gb-en.txt": "contact k ˈ ɒ n t æ k t\n",
		"tokens.txt":        "  0\n; 1\nk 2\nə 3\nv 4\nˈ 5\nɑ 6\nl 7\n",
	}
	for name, data := range files {
		if err := os.WriteFile(filepath.Join(model, name), []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return &Backend{Engine: filepath.Join(store, "engine"), Model: model, Work: store, Runner: engine}
}

func TestUnknownWordsUsesTheVoicesLexiconAndPronunciations(t *testing.T) {
	b := backend(t, &fakeEngine{})
	got, err := b.UnknownWords(voice.Request{Text: "Contact left, Kavala!", Voice: "am_michael"})
	if err != nil || !slices.Equal(got, []string{"kavala"}) {
		t.Errorf("US voice: %q, %v", got, err)
	}
	got, _ = b.UnknownWords(voice.Request{Text: "Contact left", Voice: "bm_george"})
	if !slices.Equal(got, []string{"left"}) {
		t.Errorf("British voice reads the British lexicon: %q", got)
	}
	got, err = b.UnknownWords(voice.Request{Text: "Contact left, Kavala!", Voice: "am_michael", Pronounce: map[string]string{"kavala": "k ə v ˈɑ l ə"}})
	if err != nil || len(got) != 0 {
		t.Errorf("with a pronunciation: %q, %v", got, err)
	}
	if _, err := b.UnknownWords(voice.Request{Text: "x", Voice: "am_michael", Pronounce: map[string]string{"x": "ʒ"}}); err == nil || !strings.Contains(err.Error(), "not a Kokoro phoneme") {
		t.Errorf("a phoneme outside tokens.txt gave %v", err)
	}
}

func TestSynthesizeRunsTheEngineWithRelativePaths(t *testing.T) {
	engine := &fakeEngine{}
	b := backend(t, engine)
	speech, err := b.Synthesize(context.Background(), voice.Request{
		Text: "-5 to Kavala", Voice: "am_michael", SpeedRatio: 1.25,
		Pronounce: map[string]string{"kavala": "k ə v ˈɑ l ə"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if speech.SampleRateHz != 24000 || len(speech.PCM) != 2400 {
		t.Errorf("speech = %d Hz, %d samples", speech.SampleRateHz, len(speech.PCM))
	}
	run := engine.runs[0]
	args := strings.Join(run.Args, "\n")
	for _, want := range []string{"--sid=16", "--kokoro-length-scale=0.8000", "\n--\n-5 to Kavala"} {
		if !strings.Contains(args, want) {
			t.Errorf("args lack %q:\n%s", want, args)
		}
	}
	if run.Dir != b.Model {
		t.Errorf("ran in %s, want the model directory", run.Dir)
	}
	for _, arg := range run.Args[:len(run.Args)-1] {
		if _, value, ok := strings.Cut(arg, "="); ok && filepath.IsAbs(value) {
			t.Errorf("%s names an absolute path; a comma in it would split the lexicon list", arg)
		}
	}
	if !strings.Contains(args, "--kokoro-lexicon=lexicon-us-en.txt,") {
		t.Errorf("the extra lexicon is not passed: %s", args)
	}
	if entries, _ := filepath.Glob(filepath.Join(b.Work, "work-*")); len(entries) != 0 {
		t.Errorf("the run's directory was left behind: %v", entries)
	}
}

func TestSynthesizeRefusesWordsTheEngineSkipped(t *testing.T) {
	b := backend(t, &fakeEngine{stderr: "offline-tts-kokoro-impl.h:753 OOV word skipped: 'squad's'\n"})
	_, err := b.Synthesize(context.Background(), voice.Request{Text: "squad's", Voice: "am_michael"})
	if err == nil || !strings.Contains(err.Error(), "'squad's'") {
		t.Errorf("err = %v", err)
	}
}

func TestVoicesListTheModelsEnglishSpeakers(t *testing.T) {
	voices := (&Backend{}).Voices()
	if len(voices) != 28 || voices[16].Name != "am_michael" || voices[16].Gender != "male" || voices[26].Language != "en-GB" {
		t.Errorf("voices = %+v", voices)
	}
}
