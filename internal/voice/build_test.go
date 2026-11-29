package voice

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// toneBackend speaks every line as a tone one tenth of a second per word, and
// counts its calls, so a test sees which lines were synthesized.
type toneBackend struct {
	name     string
	language string
	known    []string
	calls    []Request
}

func (b *toneBackend) Name() string        { return b.name }
func (b *toneBackend) ID() (string, error) { return b.name + "-1", nil }
func (b *toneBackend) Voices() []Voice {
	return []Voice{{Name: "sergeant", Language: b.language, Gender: "male", License: "CC0"}}
}

func (b *toneBackend) UnknownWords(r Request) ([]string, error) {
	if b.known == nil {
		return nil, nil
	}
	var unknown []string
	for _, word := range Words(r.Text) {
		if !slices.Contains(b.known, word) && r.Pronounce[word] == "" {
			unknown = append(unknown, word)
		}
	}
	return unknown, nil
}

func (b *toneBackend) Synthesize(_ context.Context, r Request) (Speech, error) {
	b.calls = append(b.calls, r)
	return tone(440, 16000, 0.1*float64(len(Words(r.Text)))), nil
}

func buildIn(t *testing.T, file string, backend Backend, cacheDir string) (BuildResult, *os.Root, error) {
	t.Helper()
	dialogue, problems := ParseDialogue([]byte(file))
	if len(problems) > 0 {
		t.Fatalf("problems: %v", problems)
	}
	staging, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { staging.Close() })
	result, err := Build(context.Background(), BuildInput{
		Dialogue: dialogue, Backends: map[string]Backend{backend.Name(): backend},
		Cache: Cache{Dir: cacheDir}, Staging: staging,
	})
	return result, staging, err
}

const twoLines = `version: 1
topic: m01
speakers:
  hq: {voice: tone/sergeant, radio: true, style: calm}
  lead: {voice: tone/sergeant}
pronounce:
  tone:
    kavala: k a v a l a
lines:
  - {id: order_move, speaker: hq, text: "Bravo 2, move to Kavala."}
  - {id: moving, speaker: lead, text: "Moving now.", style: urgent}
`

func TestBuildWritesAudioConversationAndManifest(t *testing.T) {
	backend := &toneBackend{name: "tone", language: "en"}
	result, staging, err := buildIn(t, twoLines, backend, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if len(backend.calls) != 2 {
		t.Fatalf("synthesized %d lines, want 2", len(backend.calls))
	}
	first := backend.calls[0]
	if first.Text != "Bravo two, move to Kavala." || first.Style != "calm" || first.SpeedRatio != 1 ||
		first.Pronounce["kavala"] != "k a v a l a" || len(first.Pronounce) != 1 {
		t.Errorf("first request = %+v", first)
	}
	if second := backend.calls[1]; second.Pronounce != nil || second.Style != "urgent" {
		t.Errorf("second request = %+v; it holds no pronounced word and its own style", second)
	}
	audio, err := staging.ReadFile("sound/dialogue/m01/order_move.wav")
	if err != nil {
		t.Fatal(err)
	}
	radio, _ := DecodeWAV(audio)
	dry := tone(440, 16000, 0.5)
	if len(radio.PCM) <= len(dry.PCM) {
		t.Errorf("the radio line has %d samples; the squelch should make it longer than %d", len(radio.PCM), len(dry.PCM))
	}
	conversation, _ := staging.ReadFile("dialogue/m01.bikb")
	for _, want := range []string{"class order_move", `text = "Bravo 2, move to Kavala.";`, `speech[] = { "\sound\dialogue\m01\order_move.wav" };`} {
		if !strings.Contains(string(conversation), want) {
			t.Errorf("the conversation file lacks %q:\n%s", want, conversation)
		}
	}
	manifest, _ := staging.ReadFile("dialogue/m01.json")
	if !strings.Contains(string(manifest), `"spoken": "Moving now."`) || result.Lines[1].DurationMS != 200 {
		t.Errorf("manifest = %s, result = %+v", manifest, result)
	}
}

func TestBuildReusesTheCacheAndRemovesDroppedLines(t *testing.T) {
	cache := t.TempDir()
	backend := &toneBackend{name: "tone", language: "en"}
	_, staging, err := buildIn(t, twoLines, backend, cache)
	if err != nil {
		t.Fatal(err)
	}
	// Build the same dialogue into the same staging directory with one line
	// gone and the other unchanged.
	oneLine := strings.Replace(twoLines, "  - {id: moving, speaker: lead, text: \"Moving now.\", style: urgent}\n", "", 1)
	dialogue, _ := ParseDialogue([]byte(oneLine))
	again := &toneBackend{name: "tone", language: "en"}
	result, err := Build(context.Background(), BuildInput{
		Dialogue: dialogue, Backends: map[string]Backend{"tone": again}, Cache: Cache{Dir: cache}, Staging: staging,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(again.calls) != 0 || !result.Lines[0].Cached {
		t.Errorf("the unchanged line was synthesized again: %d calls, %+v", len(again.calls), result.Lines)
	}
	if !slices.Equal(result.Removed, []string{"sound/dialogue/m01/moving.wav"}) {
		t.Errorf("removed %v", result.Removed)
	}
	if _, err := staging.Stat("sound/dialogue/m01/moving.wav"); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the dropped line's audio is still there: %v", err)
	}
}

func TestBuildRefusesEveryUnspeakableLineAndWritesNothing(t *testing.T) {
	backend := &toneBackend{name: "tone", language: "en", known: []string{"bravo", "two", "move", "to", "moving", "now"}}
	file := strings.Replace(twoLines, "Moving now.", "Moving now with the AK-47.", 1)
	file = strings.Replace(file, "    kavala: k a v a l a\n", "    other: x\n", 1)
	_, staging, err := buildIn(t, file, backend, t.TempDir())
	var unspeakable *UnspeakableError
	if !errors.As(err, &unspeakable) || len(unspeakable.Problems) != 2 {
		t.Fatalf("err = %v, want both lines refused", err)
	}
	message := err.Error()
	for _, want := range []string{"line 10 (order_move): tone does not know `kavala`", "line 11 (moving): `AK-47` cannot be read aloud one way only"} {
		if !strings.Contains(message, want) {
			t.Errorf("the error lacks %q:\n%s", want, message)
		}
	}
	if len(backend.calls) != 0 {
		t.Error("lines were synthesized although the build was refused")
	}
	entries, _ := os.ReadDir(filepath.Join(staging.Name()))
	if len(entries) != 0 {
		t.Errorf("the staging directory holds %d entries", len(entries))
	}
}

func TestBuildLeavesOtherLanguagesUnnormalized(t *testing.T) {
	backend := &toneBackend{name: "tone", language: "de"}
	if _, _, err := buildIn(t, twoLines, backend, t.TempDir()); err != nil {
		t.Fatal(err)
	}
	if got := backend.calls[0].Text; got != "Bravo 2, move to Kavala." {
		t.Errorf("a German voice got %q", got)
	}
}

func TestBuildNamesAMissingBackendOrVoice(t *testing.T) {
	file := strings.Replace(twoLines, "lead: {voice: tone/sergeant}", "lead: {voice: tone/private}", 1)
	_, _, err := buildIn(t, strings.Replace(file, "tone/sergeant, radio", "other/sergeant, radio", 1), &toneBackend{name: "tone", language: "en"}, t.TempDir())
	if err == nil || !strings.Contains(err.Error(), `"other", which is not set up`) || !strings.Contains(err.Error(), `"tone/private", which tone does not have`) {
		t.Fatalf("err = %v", err)
	}
}

// The cases are sherpa-onnx 2.0.3's own split, measured by passing each text
// to sherpa-onnx-offline-tts and reading which words it reported skipping.
func TestWordsSplitsWhereSherpaOnnxDoes(t *testing.T) {
	cases := map[string][]string{
		"Squad's anti-tank team, e.g. now!":   {"squad's", "anti", "tank", "team", "e", "g", "now"},
		"alpha/bravo alpha—bravo alpha_bravo": {"alpha/bravo", "alpha—bravo", "alpha_bravo"},
		"'go' (left) don't…stop; x:y?":        {"'go'", "(left)", "don't", "stop", "x", "y"},
	}
	for text, want := range cases {
		if got := Words(text); !slices.Equal(got, want) {
			t.Errorf("Words(%q) = %q, want %q", text, got, want)
		}
	}
}

func TestSayUsesTheCacheAndChecksTheLine(t *testing.T) {
	backend := &toneBackend{name: "tone", language: "en-US", known: []string{"move", "up", "two"}}
	in := SayInput{Backends: map[string]Backend{"tone": backend}, Cache: Cache{Dir: t.TempDir()}, Voice: "tone/sergeant", Text: "Move up 2", SpeedRatio: 1}
	speech, cached, err := Say(context.Background(), in)
	if err != nil || cached || speech.Duration().Milliseconds() != 300 {
		t.Fatalf("first say: %v, cached %v, %v", speech.Duration(), cached, err)
	}
	if backend.calls[0].Text != "Move up two" {
		t.Errorf("the number was not spelled out: %q", backend.calls[0].Text)
	}
	if _, cached, _ := Say(context.Background(), in); !cached || len(backend.calls) != 1 {
		t.Errorf("a second say was not served from the cache")
	}
	in.Radio = true
	if _, cached, err := Say(context.Background(), in); !cached || err != nil {
		t.Errorf("the radio effect spoke the line again: %v", err)
	}
	for text, want := range map[string]string{"Move out": "does not know `out`", "": "empty", "Move\tup": "one line"} {
		in.Text = text
		if _, _, err := Say(context.Background(), in); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("Say(%q): %v, want %q", text, err, want)
		}
	}
	in.Text, in.Voice = "Move up", "sergeant"
	if _, _, err := Say(context.Background(), in); err == nil || !strings.Contains(err.Error(), "<backend>/<voice>") {
		t.Errorf("a bare voice name gave %v", err)
	}
}
