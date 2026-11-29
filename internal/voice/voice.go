// Package voice turns an agent's dialogue file into audio a mission plays: one
// WAV per line, a conversation file for kbTell, and a manifest. Engines sit
// behind Backend, so the built-in Kokoro engine and a program the user brings
// are interchangeable.
package voice

import (
	"context"
	"regexp"
)

// Request is one line as a backend receives it.
type Request struct {
	// Text is what the engine speaks, numbers already spelled out.
	Text string `json:"text"`
	// Voice is the backend's own voice name, without the backend prefix.
	Voice      string  `json:"voice"`
	SpeedRatio float64 `json:"speed_ratio"`
	// Style is a delivery note for backends that take one; others ignore it.
	Style string `json:"style,omitempty"`
	// Pronounce maps a lowercase word to the backend's phonemes. It holds only
	// the words of this line, so one line's pronunciations never change
	// another line's cache key.
	Pronounce map[string]string `json:"pronounce,omitempty"`
}

// Voice describes one voice a backend offers.
type Voice struct {
	Name     string `json:"name"`
	Language string `json:"language"`
	Gender   string `json:"gender"`
	License  string `json:"license"`
}

// Backend is a text-to-speech engine. A future low-latency or streaming engine
// adds its own optional interface beside this one rather than changing it.
type Backend interface {
	// Name is the prefix of the backend's voices, as in "kokoro/am_michael".
	Name() string
	// ID names everything that changes the audio for a given request: the
	// engine and model versions, or a program's bytes. It is part of every
	// cache key, so it is computed only when a line is synthesized.
	ID() (string, error)
	Voices() []Voice
	// UnknownWords lists the words of the request the engine cannot say.
	// A backend without a fixed lexicon returns none.
	UnknownWords(r Request) ([]string, error)
	Synthesize(ctx context.Context, r Request) (Speech, error)
}

// BackendName is the form of a backend's name and of a voice name within it.
var BackendName = regexp.MustCompile(`^[a-z0-9_-]{1,32}$`)
