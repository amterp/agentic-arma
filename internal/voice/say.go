package voice

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode"
)

// SayInput is one line spoken on its own, for listening to a voice.
type SayInput struct {
	Backends   map[string]Backend
	Cache      Cache
	NoCache    bool
	Voice      string // "<backend>/<voice>"
	Text       string
	SpeedRatio float64
	Style      string
	Radio      bool
	// Pronounce gives words the backend does not know, as in a dialogue
	// file's pronounce section for this backend.
	Pronounce map[string]string
}

// Say speaks one line through the same checks, cache and radio effect as
// Build.
func Say(ctx context.Context, in SayInput) (Speech, bool, error) {
	text := strings.TrimSpace(in.Text)
	switch {
	case text == "":
		return Speech{}, false, errors.New("the text is empty")
	case strings.ContainsFunc(text, unicode.IsControl):
		return Speech{}, false, errors.New("the text must be one line, with no tabs or control characters")
	case len([]rune(text)) > MaxTextCharacters:
		return Speech{}, false, fmt.Errorf("the text is longer than %d characters", MaxTextCharacters)
	case in.SpeedRatio < MinSpeedRatio || in.SpeedRatio > MaxSpeedRatio:
		return Speech{}, false, fmt.Errorf("the speed ratio must be from %g to %g", MinSpeedRatio, MaxSpeedRatio)
	}
	backendName, voiceName, ok := SplitVoice(in.Voice)
	if !ok {
		return Speech{}, false, fmt.Errorf("%q is not a voice name; write it as <backend>/<voice>, such as kokoro/am_michael", in.Voice)
	}
	backend := in.Backends[backendName]
	if backend == nil {
		return Speech{}, false, fmt.Errorf("the backend %q is not set up. Run `aarma voice list` to see what is ready", backendName)
	}
	if !slices.ContainsFunc(backend.Voices(), func(v Voice) bool { return v.Name == voiceName }) {
		return Speech{}, false, fmt.Errorf("%s has no voice %q. Run `aarma voice list --backend %s`", backendName, voiceName, backendName)
	}
	speaker := Speaker{Voice: in.Voice, SpeedRatio: in.SpeedRatio, Radio: in.Radio, Style: in.Style}
	dialogue := Dialogue{
		Speakers:  map[string]Speaker{"speaker": speaker},
		Pronounce: map[string]map[string]string{backendName: in.Pronounce},
		Lines:     []Line{{ID: "say", Speaker: "speaker", Text: text, FileLine: 1}},
	}
	planned, err := plan(dialogue, in.Backends, func(string) string {
		return "Give each with --pronounce <word>=<phonemes>, or reword the line."
	})
	var unspeakable *UnspeakableError
	if errors.As(err, &unspeakable) {
		return Speech{}, false, errors.New(unspeakable.Problems[0].Message)
	}
	if err != nil {
		return Speech{}, false, err
	}
	speech, _, cached, err := BuildInput{Cache: in.Cache, NoCache: in.NoCache}.render(ctx, planned[0])
	return speech, cached, err
}
