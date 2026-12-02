package cli

import (
	"context"
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/amterp/agentic-arma/internal/bridge/protocol"
	"github.com/amterp/agentic-arma/internal/gamedata"
	"github.com/amterp/ra"
)

type dumpMusicCommand struct {
	bridgeFlags
	used *bool
}

func (c dumpMusicCommand) run(ctx context.Context, stdout, stderr io.Writer, deps Dependencies) int {
	started := deps.Clock.Now()
	store, running, driver, status, code := c.startDumpOn(ctx, stderr, deps)
	if code != 0 {
		return code
	}
	dump, err := gamedata.DumpMusic(ctx, configPager(driver, status, protocol.MusicTracks),
		configPager(driver, status, protocol.ConfigClasses), gamedata.NewSource(*running.identity, deps.Clock.Now()))
	var path string
	var sizeBytes int
	if err == nil {
		path, sizeBytes, err = store.SaveMusic(dump)
	}
	if err != nil {
		fmt.Fprintf(stderr, "%s %s: nothing was written, and an earlier dump is unchanged: %v\n", name, c.name, err)
		return exitIncomplete
	}
	ok := printJSON(stdout, stderr, c.name, struct {
		Dump              string         `json:"dump"`
		GameVersion       string         `json:"game_version"`
		ModsetFingerprint string         `json:"modset_fingerprint"`
		Counts            map[string]int `json:"counts"`
		SizeBytes         int            `json:"size_bytes"`
		ElapsedMs         int64          `json:"elapsed_ms"`
		Path              string         `json:"path"`
	}{
		Dump: "music", GameVersion: dump.Source.GameVersion, ModsetFingerprint: dump.Source.ModsetFingerprint,
		Counts:    map[string]int{"tracks": len(dump.Tracks), "moods": len(dump.Moods())},
		SizeBytes: sizeBytes, ElapsedMs: deps.Clock.Now().Sub(started).Milliseconds(), Path: path,
	})
	if !ok {
		return exitIncomplete
	}
	return 0
}

type musicCommand struct {
	used               *bool
	text, mood, modset *string
	offset, limit      *int
}

func registerMusic(root *ra.Cmd, stdout io.Writer) musicCommand {
	cmd := newCommand("music", "List the dumped music tracks by name or mood. Works with the game closed.", stdout)
	return musicCommand{
		used: must(root.RegisterCmd(cmd)),
		text: must(ra.NewString("text").SetOptional(true).
			SetUsage("Part of a track's class name or display name, in any case.").Register(cmd)),
		mood: must(ra.NewString("mood").SetFlagOnly(true).SetOptional(true).
			SetUsage("Only tracks of this mood, by its class or display name, as the moods list gives them.").Register(cmd)),
		modset: registerModsetFlag(cmd),
		offset: must(ra.NewInt("offset").SetFlagOnly(true).SetOptional(true).SetDefault(0).
			SetMin(0, true).SetUsage("Skip this many tracks.").Register(cmd)),
		limit: must(ra.NewInt("limit").SetFlagOnly(true).SetOptional(true).SetDefault(50).
			SetMin(1, true).SetMax(200, true).SetUsage("Maximum tracks per page.").Register(cmd)),
	}
}

const musicNote = "Use class_name to play a track. duration_s is the length declared in config. Source fields describe the config class. " + gameTextNote

func (c musicCommand) run(ctx context.Context, stdout, stderr io.Writer, deps Dependencies) int {
	store, err := gameStore(deps)
	if err != nil {
		return noDump(stderr, "music", err)
	}
	running := glanceAtGame(ctx, deps)
	music, err := store.Music(*c.modset, running.fingerprint())
	if err != nil {
		return noDump(stderr, "music", err)
	}
	asked, mood := strings.TrimSpace(*c.text), strings.TrimSpace(*c.mood)
	found := music.Find(asked, mood)
	start := min(*c.offset, len(found))
	end := min(start+*c.limit, len(found))
	output := struct {
		Source     dumpSource            `json:"source"`
		Note       string                `json:"note"`
		Asked      string                `json:"asked"`
		Mood       string                `json:"mood,omitempty"`
		Matches    []gamedata.MusicTrack `json:"matches"`
		Total      int                   `json:"total"`
		NextOffset *int                  `json:"next_offset"`
		Moods      []gamedata.MusicMood  `json:"moods"`
	}{
		Source: describeSource(music.Source, running, "music"), Note: musicNote,
		Asked: asked, Mood: mood, Matches: slices.Clip(found[start:end]), Total: len(found), Moods: music.Moods(),
	}
	if end < len(found) {
		output.NextOffset = &end
	}
	if !printJSON(stdout, stderr, "music", output) {
		return exitIncomplete
	}
	if len(found) == 0 && (asked != "" || mood != "") {
		fmt.Fprintf(stderr, "%s music: no track matches the query in the dump (%s)\n", name, output.Source)
		return exitFailed
	}
	return 0
}
