package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"unicode"

	"github.com/amterp/agentic-arma/internal/voice"
	"github.com/amterp/agentic-arma/internal/voice/command"
	"github.com/amterp/agentic-arma/internal/voice/fetch"
	"github.com/amterp/agentic-arma/internal/voice/kokoro"
	"github.com/amterp/ra"
)

const dialogueMaxBytes = 1 << 20

type voiceCommand struct {
	used, fetch, list, say, build *bool
	listBackend                   *string
	sayVoice, sayText, sayOut     *string
	saySpeed                      *float64
	sayStyle                      *string
	sayPronounce                  *[]string
	sayRadio, sayNoCache          *bool
	buildFile, buildStaging       *string
	buildNoCache                  *bool
	usage                         func()
}

func registerVoice(root *ra.Cmd, stdout io.Writer) voiceCommand {
	group := newCommand("voice", "Make spoken mission dialogue with a local text-to-speech engine.", stdout)
	fetchCmd := newCommand("fetch", "Download and install the pinned Kokoro speech engine and model, about 165 MB on Linux and 390 MB on Windows. Only the user runs this.", stdout)
	list := newCommand("list", "List the voices of every installed or configured backend, and whether each backend is ready.", stdout)
	say := newCommand("say", "Speak one line to a WAV file, to hear a voice.", stdout)
	build := newCommand("build", "Turn a dialogue file into WAVs, a conversation file and a manifest in a staging directory, ready to sync into the mission.", stdout)
	noCache := func(cmd *ra.Cmd) *bool {
		return must(ra.NewBool("no-cache").SetFlagOnly(true).
			SetUsage("Speak every line again instead of using the cache, for an engine whose output changed in a way aarma cannot see.").Register(cmd))
	}
	return voiceCommand{
		used:  must(root.RegisterCmd(group)),
		fetch: must(group.RegisterCmd(fetchCmd)),
		list:  must(group.RegisterCmd(list)),
		say:   must(group.RegisterCmd(say)),
		build: must(group.RegisterCmd(build)),
		listBackend: must(ra.NewString("backend").SetFlagOnly(true).SetOptional(true).
			SetUsage("List only this backend's voices.").Register(list)),
		sayVoice: must(ra.NewString("voice").SetUsage("The voice, as <backend>/<voice>, such as kokoro/am_michael.").Register(say)),
		sayText:  must(ra.NewString("text").SetUsage("The line to speak.").Register(say)),
		sayOut: must(ra.NewString("out").SetFlagOnly(true).
			SetUsage("The WAV file to write. Only a new file or an earlier WAV is written over.").Register(say)),
		saySpeed: must(ra.NewFloat64("speed-ratio").SetFlagOnly(true).SetOptional(true).SetDefault(1).
			SetMin(voice.MinSpeedRatio, true).SetMax(voice.MaxSpeedRatio, true).SetUsage("How fast to speak; 1 is normal.").Register(say)),
		sayStyle: must(ra.NewString("style").SetFlagOnly(true).SetOptional(true).
			SetUsage("How to deliver the line, for backends that take a style; Kokoro ignores it.").Register(say)),
		sayPronounce: must(ra.NewStringSlice("pronounce").SetFlagOnly(true).SetOptional(true).SetDefault([]string{}).
			SetUsage("A word the backend does not know and how to say it, as <word>=<phonemes> in the backend's own phonemes, as a dialogue file's pronounce section takes them. Repeat for each word.").Register(say)),
		sayRadio: must(ra.NewBool("radio").SetFlagOnly(true).
			SetUsage("Make it sound like a radio transmission.").Register(say)),
		sayNoCache:   noCache(say),
		buildFile:    must(ra.NewString("dialogue-file").SetUsage("The dialogue file (YAML).").Register(build)),
		buildStaging: must(ra.NewString("staging-dir").SetUsage("The directory to write into, created if missing; sync it into the mission afterward.").Register(build)),
		buildNoCache: noCache(build),
		usage:        func() { _ = parse(group, []string{"--help"}) },
	}
}

func (c voiceCommand) run(ctx context.Context, stdout, stderr io.Writer, deps Dependencies) int {
	switch {
	case *c.fetch:
		return c.runFetch(ctx, stdout, stderr, deps)
	case *c.list:
		return c.runList(stdout, stderr, deps)
	case *c.say:
		return c.runSay(ctx, stdout, stderr, deps)
	case *c.build:
		return c.runBuild(ctx, stdout, stderr, deps)
	}
	c.usage()
	return 0
}

func voiceStore(deps Dependencies) (fetch.Store, error) {
	cache, err := deps.CacheDir()
	if err != nil {
		return fetch.Store{}, fmt.Errorf("find the user cache: %w", err)
	}
	return fetch.OpenStore(cache)
}

func (c voiceCommand) runFetch(ctx context.Context, stdout, stderr io.Writer, deps Dependencies) int {
	op := "voice fetch"
	store, err := voiceStore(deps)
	if err != nil {
		fmt.Fprintf(stderr, "%s %s: %v\n", name, op, err)
		return exitFailed
	}
	engine, ok := fetch.Engine()
	if !ok {
		fmt.Fprintf(stderr, "%s %s: no sherpa-onnx build is pinned for %s/%s. Configure your own engine in %s instead\n", name, op, runtime.GOOS, runtime.GOARCH, command.ConfigFile)
		return exitFailed
	}
	client := deps.VoiceHTTP
	if client == nil {
		client = fetch.NewClient()
	}
	var results []fetch.Result
	for _, asset := range []fetch.Asset{engine, fetch.Model} {
		if !store.Installed(asset) {
			fmt.Fprintf(stderr, "%s %s: downloading %s %s (%.0f MB) from %s\n", name, op, asset.Name, asset.Version, float64(asset.SizeBytes)/1e6, asset.URL)
		}
		result, err := store.Fetch(ctx, client, asset, fetch.DefaultLimits)
		if err != nil {
			fmt.Fprintf(stderr, "%s %s: %v. Kokoro voices stay unavailable until a fetch succeeds; run it again, and check the network if it fails the same way\n", name, op, err)
			return exitFailed
		}
		results = append(results, result)
	}
	return printResult(stdout, stderr, op, struct {
		Store  string         `json:"store"`
		Assets []fetch.Result `json:"assets"`
		Note   string         `json:"note"`
	}{store.Dir, results, "Each download was checked against the size and SHA-256 pinned in this aarma build before it was unpacked. Nothing was fetched for an asset already installed."})
}

// voiceBackends returns every backend that is set up, and a problem for each
// one that is not, keyed by backend name.
func voiceBackends(deps Dependencies) (map[string]voice.Backend, map[string]string, error) {
	runner := deps.VoiceRunner
	if runner == nil {
		runner = voice.ExecRunner{}
	}
	backends := map[string]voice.Backend{}
	problems := map[string]string{}
	store, err := voiceStore(deps)
	if err != nil {
		return nil, nil, err
	}
	if k, err := kokoro.New(store, runner); err != nil {
		problems["kokoro"] = err.Error()
	} else {
		backends["kokoro"] = k
	}
	dir, err := voiceConfigDir(deps)
	if err != nil {
		return nil, nil, err
	}
	config, err := command.Load(dir)
	if err != nil {
		return nil, nil, err
	}
	for name, backend := range config.NewBackends(runner) {
		backends[name] = backend
	}
	return backends, problems, nil
}

// voiceConfigDir is where voice.json lives: beside preferences.md under Local
// AppData on Windows, and in the user's configuration directory elsewhere.
func voiceConfigDir(deps Dependencies) (string, error) {
	local, err := deps.appData()
	if err == nil {
		return filepath.Join(local, name), nil
	}
	if runtime.GOOS == "windows" {
		return "", fmt.Errorf("locate Local AppData: %w", err)
	}
	config, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(config, name), nil
}

type voiceBackendListing struct {
	Name    string        `json:"name"`
	Ready   bool          `json:"ready"`
	Problem string        `json:"problem,omitempty"`
	Voices  []voice.Voice `json:"voices"`
}

func (c voiceCommand) runList(stdout, stderr io.Writer, deps Dependencies) int {
	op := "voice list"
	backends, problems, err := voiceBackends(deps)
	if err != nil {
		fmt.Fprintf(stderr, "%s %s: %v\n", name, op, err)
		return exitFailed
	}
	var listings []voiceBackendListing
	if problem, ok := problems["kokoro"]; ok {
		listings = append(listings, voiceBackendListing{Name: "kokoro", Problem: problem, Voices: (&kokoro.Backend{}).Voices()})
	}
	for backendName, backend := range backends {
		listings = append(listings, voiceBackendListing{Name: backendName, Ready: true, Voices: backend.Voices()})
	}
	slices.SortFunc(listings, func(a, b voiceBackendListing) int { return strings.Compare(a.Name, b.Name) })
	if only := *c.listBackend; only != "" {
		listings = slices.DeleteFunc(listings, func(l voiceBackendListing) bool { return l.Name != only })
		if len(listings) == 0 {
			fmt.Fprintf(stderr, "%s %s: no backend is named %q. Kokoro is installed by `aarma voice fetch`; other backends are configured in %s\n", name, op, only, command.ConfigFile)
			return exitFailed
		}
	}
	dir, _ := voiceConfigDir(deps)
	return printResult(stdout, stderr, op, struct {
		Backends []voiceBackendListing `json:"backends"`
		Config   string                `json:"config"`
	}{listings, filepath.Join(dir, command.ConfigFile)})
}

func (c voiceCommand) runSay(ctx context.Context, stdout, stderr io.Writer, deps Dependencies) int {
	op := "voice say"
	out := *c.sayOut
	if !strings.EqualFold(filepath.Ext(out), ".wav") {
		fmt.Fprintf(stderr, "%s %s: --out must name a .wav file\n", name, op)
		return exitUsage
	}
	if info, err := os.Lstat(out); err == nil && !info.Mode().IsRegular() {
		fmt.Fprintf(stderr, "%s %s: %s exists and is not a regular file\n", name, op, out)
		return exitFailed
	}
	pronounce := map[string]string{}
	for _, entry := range *c.sayPronounce {
		word, phonemes, ok := strings.Cut(entry, "=")
		word, phonemes = strings.TrimSpace(word), strings.TrimSpace(phonemes)
		if !ok || word == "" || phonemes == "" || strings.ContainsFunc(word, unicode.IsSpace) {
			fmt.Fprintf(stderr, "%s %s: --pronounce %q must be <word>=<phonemes>, with one word\n", name, op, entry)
			return exitUsage
		}
		pronounce[strings.ToLower(word)] = phonemes
	}
	backends, _, err := voiceBackends(deps)
	if err != nil {
		fmt.Fprintf(stderr, "%s %s: %v\n", name, op, err)
		return exitFailed
	}
	store, _ := voiceStore(deps)
	speech, cached, err := voice.Say(ctx, voice.SayInput{
		Pronounce: pronounce,
		Backends:  backends, Cache: voice.Cache{Dir: filepath.Join(store.Dir, "lines")}, NoCache: *c.sayNoCache,
		Voice: *c.sayVoice, Text: *c.sayText, SpeedRatio: *c.saySpeed, Style: *c.sayStyle, Radio: *c.sayRadio,
	})
	if err != nil {
		fmt.Fprintf(stderr, "%s %s: %v\n", name, op, err)
		return exitFailed
	}
	data, err := voice.EncodeWAV(speech)
	if err == nil {
		err = os.WriteFile(out, data, 0o644)
	}
	if err != nil {
		fmt.Fprintf(stderr, "%s %s: write %s: %v\n", name, op, out, err)
		return exitFailed
	}
	return printResult(stdout, stderr, op, struct {
		File         string `json:"file"`
		DurationMS   int64  `json:"duration_ms"`
		SampleRateHz int    `json:"sample_rate_hz"`
		Cached       bool   `json:"cached"`
	}{out, speech.Duration().Milliseconds(), speech.SampleRateHz, cached})
}

func (c voiceCommand) runBuild(ctx context.Context, stdout, stderr io.Writer, deps Dependencies) int {
	op := "voice build"
	file := *c.buildFile
	data, err := readDialogueFile(file)
	if err != nil {
		fmt.Fprintf(stderr, "%s %s: %v\n", name, op, err)
		return exitFailed
	}
	dialogue, problems := voice.ParseDialogue(data)
	if len(problems) > 0 {
		fmt.Fprintf(stderr, "%s %s: %s has %d problem(s); nothing was built:\n", name, op, file, len(problems))
		for _, problem := range problems {
			fmt.Fprintf(stderr, "  %s\n", problem)
		}
		return exitFailed
	}
	backends, _, err := voiceBackends(deps)
	if err != nil {
		fmt.Fprintf(stderr, "%s %s: %v\n", name, op, err)
		return exitFailed
	}
	if err := os.MkdirAll(*c.buildStaging, 0o755); err != nil {
		fmt.Fprintf(stderr, "%s %s: create the staging directory: %v\n", name, op, err)
		return exitFailed
	}
	staging, err := os.OpenRoot(*c.buildStaging)
	if err != nil {
		fmt.Fprintf(stderr, "%s %s: %v\n", name, op, err)
		return exitFailed
	}
	defer staging.Close()
	store, _ := voiceStore(deps)
	result, err := voice.Build(ctx, voice.BuildInput{
		Dialogue: dialogue, Backends: backends, Cache: voice.Cache{Dir: filepath.Join(store.Dir, "lines")},
		NoCache: *c.buildNoCache, Staging: staging,
	})
	var unspeakable *voice.UnspeakableError
	if errors.As(err, &unspeakable) {
		fmt.Fprintf(stderr, "%s %s: %d line(s) in %s cannot be spoken as written; nothing was built:\n", name, op, len(unspeakable.Problems), file)
		for _, problem := range unspeakable.Problems {
			fmt.Fprintf(stderr, "  %s\n", problem)
		}
		return exitFailed
	}
	if err != nil {
		fmt.Fprintf(stderr, "%s %s: %v. The staging directory may hold part of this build; run it again once the cause is fixed\n", name, op, err)
		return exitFailed
	}
	next := "Sync the staging directory into the mission with `aarma sync`, then play a line with kbAddTopic and kbTell; each line's duration_ms says how long it speaks."
	if len(result.Removed) > 0 {
		next += " The sounds under removed are gone from the staging directory only: sync never deletes a file from the mission, so a mission synced before keeps them, unused."
	}
	return printResult(stdout, stderr, op, struct {
		voice.BuildResult
		Next string `json:"next"`
	}{result, next})
}

func readDialogueFile(path string) ([]byte, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() > dialogueMaxBytes {
		return nil, fmt.Errorf("%s must be a regular file of at most %d bytes", path, dialogueMaxBytes)
	}
	return os.ReadFile(path)
}
