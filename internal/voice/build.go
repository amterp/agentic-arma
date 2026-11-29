package voice

import (
	"context"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"slices"
	"strings"
	"unicode"
)

// BuildInput is one dialogue file and where its output goes.
type BuildInput struct {
	Dialogue Dialogue
	// Backends maps a backend name to the engine behind it.
	Backends map[string]Backend
	Cache    Cache
	// NoCache synthesizes every line again, for an engine whose output
	// changed in a way its ID does not show.
	NoCache bool
	// Staging is the directory the agent syncs into the mission.
	Staging *os.Root
}

// BuiltLine is one line's result.
type BuiltLine struct {
	ID         string `json:"id"`
	DurationMS int64  `json:"duration_ms"`
	Cached     bool   `json:"cached"`
	File       string `json:"file"`
}

// BuildResult says what Build wrote.
type BuildResult struct {
	Topic        string      `json:"topic"`
	Lines        []BuiltLine `json:"lines"`
	Conversation string      `json:"conversation"`
	Manifest     string      `json:"manifest"`
	// Removed lists the audio files of lines an earlier build made that this
	// dialogue no longer has, now deleted from the staging directory. Sync
	// deletes nothing, so a mission synced before still holds them.
	Removed []string `json:"removed"`
}

// LineProblem is a line that cannot be spoken as written.
type LineProblem struct {
	LineID   string
	FileLine int
	Message  string
}

func (p LineProblem) String() string {
	return fmt.Sprintf("line %d (%s): %s", p.FileLine, p.LineID, p.Message)
}

// UnspeakableError lists every line that cannot be spoken, so the author can
// fix them all before any audio is made.
type UnspeakableError struct{ Problems []LineProblem }

func (e *UnspeakableError) Error() string {
	lines := make([]string, len(e.Problems))
	for i, problem := range e.Problems {
		lines[i] = problem.String()
	}
	return strings.Join(lines, "\n")
}

type plannedLine struct {
	line    Line
	speaker Speaker
	backend Backend
	request Request
}

// Build checks every line, then makes the audio, the conversation file and the
// manifest. It writes nothing when any line cannot be spoken.
func Build(ctx context.Context, in BuildInput) (BuildResult, error) {
	planned, err := plan(in.Dialogue, in.Backends, func(backend string) string {
		return fmt.Sprintf("Add each under `pronounce: %s:`, or reword the line.", backend)
	})
	if err != nil {
		return BuildResult{}, err
	}
	topic := in.Dialogue.Topic
	result := BuildResult{Topic: topic, Conversation: ConversationPath(topic), Manifest: ManifestPath(topic)}
	manifest := Manifest{Version: ManifestFormatVersion, Topic: topic}
	audio := map[string][]byte{}
	for _, item := range planned {
		speech, key, cached, err := in.render(ctx, item)
		if err != nil {
			return BuildResult{}, fmt.Errorf("line %d (%s): %w", item.line.FileLine, item.line.ID, err)
		}
		data, err := EncodeWAV(speech)
		if err != nil {
			return BuildResult{}, fmt.Errorf("line %s: %w", item.line.ID, err)
		}
		file := SoundPath(topic, item.line.ID)
		audio[file] = data
		duration := speech.Duration().Milliseconds()
		result.Lines = append(result.Lines, BuiltLine{item.line.ID, duration, cached, file})
		manifest.Lines = append(manifest.Lines, ManifestLine{
			ID: item.line.ID, Speaker: item.line.Speaker, Voice: item.speaker.Voice,
			Text: item.line.Text, Spoken: item.request.Text, DurationMS: duration, CacheKey: key, File: file,
		})
	}
	removed, err := writeOutput(in.Staging, in.Dialogue, manifest, audio)
	if err != nil {
		return BuildResult{}, err
	}
	result.Removed = removed
	if result.Removed == nil {
		result.Removed = []string{}
	}
	return result, nil
}

// plan resolves each line's backend and request, and collects every line that
// cannot be spoken before anything is synthesized. addPronunciation says how
// the caller's user gives a backend a word it does not know.
func plan(dialogue Dialogue, backends map[string]Backend, addPronunciation func(backend string) string) ([]plannedLine, error) {
	var planned []plannedLine
	var problems []LineProblem
	report := func(line Line, format string, args ...any) {
		problems = append(problems, LineProblem{line.ID, line.FileLine, fmt.Sprintf(format, args...)})
	}
	for _, line := range dialogue.Lines {
		speaker := dialogue.Speakers[line.Speaker]
		backendName, voiceName, _ := SplitVoice(speaker.Voice)
		backend := backends[backendName]
		if backend == nil {
			report(line, "the speaker %s uses the backend %q, which is not set up. Run `aarma voice list` to see what is ready.", line.Speaker, backendName)
			continue
		}
		voiceIndex := slices.IndexFunc(backend.Voices(), func(v Voice) bool { return v.Name == voiceName })
		if voiceIndex < 0 {
			report(line, "the speaker %s uses %q, which %s does not have. Run `aarma voice list --backend %s`.", line.Speaker, speaker.Voice, backendName, backendName)
			continue
		}
		text := line.Text
		if line.Spoken != "" {
			text = line.Spoken
		}
		if strings.HasPrefix(backend.Voices()[voiceIndex].Language, "en") {
			var unspoken []string
			text, unspoken = NormalizeEnglish(text)
			if len(unspoken) > 0 {
				report(line, "%s cannot be read aloud one way only. Write the line's `spoken` field with the words to say.", quoteList(unspoken))
				continue
			}
		}
		style := speaker.Style
		if line.Style != "" {
			style = line.Style
		}
		request := Request{
			Text: text, Voice: voiceName, SpeedRatio: speaker.SpeedRatio, Style: style,
			Pronounce: pronunciationsIn(text, dialogue.Pronounce[backendName]),
		}
		unknown, err := backend.UnknownWords(request)
		if err != nil {
			return nil, fmt.Errorf("line %d (%s): %w", line.FileLine, line.ID, err)
		}
		if len(unknown) > 0 {
			report(line, "%s does not know %s. %s", backendName, quoteList(unknown), addPronunciation(backendName))
			continue
		}
		planned = append(planned, plannedLine{line, speaker, backend, request})
	}
	if len(problems) > 0 {
		return nil, &UnspeakableError{problems}
	}
	return planned, nil
}

// pronunciationsIn keeps only the pronunciations of words this line holds, so
// a line's cache key changes only when its own words do.
func pronunciationsIn(text string, all map[string]string) map[string]string {
	if len(all) == 0 {
		return nil
	}
	var kept map[string]string
	for _, word := range Words(text) {
		if phonemes, ok := all[word]; ok {
			if kept == nil {
				kept = map[string]string{}
			}
			kept[word] = phonemes
		}
	}
	return kept
}

// Words splits text into the lowercase words a pronunciation is keyed by. It
// splits where sherpa-onnx does, on whitespace and , . ; : ! ? … and the
// hyphen, and nowhere else, so "squad's", "alpha/bravo" and "'go'" are each
// one word (measured against sherpa-onnx 2.0.3).
func Words(text string) []string {
	return strings.FieldsFunc(strings.ToLower(text), func(r rune) bool {
		return unicode.IsSpace(r) || strings.ContainsRune(",.;:!?…-", r)
	})
}

func quoteList(words []string) string {
	quoted := make([]string, len(words))
	for i, word := range words {
		quoted[i] = "`" + word + "`"
	}
	return strings.Join(quoted, ", ")
}

// render makes one line's audio: from the cache or the backend, then through
// the radio effect when the speaker has one. The cache holds the dry engine
// output, so changing the effect never speaks a line again.
func (in BuildInput) render(ctx context.Context, item plannedLine) (speech Speech, key string, cached bool, err error) {
	id, err := item.backend.ID()
	if err != nil {
		return Speech{}, "", false, err
	}
	if key, err = CacheKey(id, item.request); err != nil {
		return Speech{}, "", false, err
	}
	if speech, cached, err = in.speech(ctx, item, key); err != nil {
		return Speech{}, "", false, err
	}
	if item.speaker.Radio {
		seed, _ := hex.DecodeString(key[:16])
		if speech, err = Radio(speech, binary.BigEndian.Uint64(seed)); err != nil {
			return Speech{}, "", false, err
		}
	}
	return speech, key, cached, nil
}

func (in BuildInput) speech(ctx context.Context, item plannedLine, key string) (Speech, bool, error) {
	if !in.NoCache {
		speech, found, err := in.Cache.Get(key)
		if err != nil {
			return Speech{}, false, err
		}
		if found {
			return speech, true, nil
		}
	}
	speech, err := item.backend.Synthesize(ctx, item.request)
	if err != nil {
		return Speech{}, false, err
	}
	if err := speech.check(); err != nil {
		return Speech{}, false, fmt.Errorf("%s returned unusable audio: %w", item.backend.Name(), err)
	}
	if err := in.Cache.Put(key, speech); err != nil {
		return Speech{}, false, err
	}
	return speech, false, nil
}

// writeOutput writes the audio, then the conversation file and the manifest,
// and removes the audio of lines the previous build made that are gone now.
func writeOutput(staging *os.Root, dialogue Dialogue, manifest Manifest, audio map[string][]byte) ([]string, error) {
	topic := dialogue.Topic
	previous, _ := staging.ReadFile(ManifestPath(topic))
	old, _ := readManifest(previous)
	for file, data := range audio {
		if err := staging.MkdirAll(path.Dir(file), 0o755); err != nil {
			return nil, fmt.Errorf("create %s: %w", path.Dir(file), err)
		}
		if err := staging.WriteFile(file, data, 0o644); err != nil {
			return nil, fmt.Errorf("write %s: %w", file, err)
		}
	}
	if err := staging.MkdirAll("dialogue", 0o755); err != nil {
		return nil, fmt.Errorf("create dialogue: %w", err)
	}
	if err := staging.WriteFile(ConversationPath(topic), Conversation(dialogue), 0o644); err != nil {
		return nil, fmt.Errorf("write %s: %w", ConversationPath(topic), err)
	}
	encoded, err := manifest.encode()
	if err != nil {
		return nil, err
	}
	if err := staging.WriteFile(ManifestPath(topic), encoded, 0o644); err != nil {
		return nil, fmt.Errorf("write %s: %w", ManifestPath(topic), err)
	}
	written := map[string]bool{}
	for file := range audio {
		written[strings.ToLower(file)] = true
	}
	var removed []string
	if old.Topic == topic {
		for _, line := range old.Lines {
			// The old manifest is a file in the agent's directory, so only a
			// path this build would itself have written is ever removed. Names
			// are compared ignoring case, because on Windows a renamed line
			// that differs only in case is the file just written.
			file := SoundPath(topic, line.ID)
			if !Identifier.MatchString(line.ID) || line.File != file || written[strings.ToLower(file)] {
				continue
			}
			if err := staging.Remove(file); err == nil {
				removed = append(removed, file)
			} else if !errors.Is(err, fs.ErrNotExist) {
				return nil, fmt.Errorf("remove %s: %w", file, err)
			}
		}
	}
	return removed, nil
}
