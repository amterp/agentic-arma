package cli_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/amterp/agentic-arma/internal/bridge/bridgetest"
	"github.com/amterp/agentic-arma/internal/bridge/protocol"
	"github.com/amterp/agentic-arma/internal/cli"
	"github.com/amterp/agentic-arma/internal/game"
	"github.com/amterp/agentic-arma/internal/workspace"
)

func TestWorkspaceBatchAndCheckpoint(t *testing.T) {
	root := t.TempDir()
	workspaces := filepath.Join(root, "workspaces")
	source := filepath.Join(root, "fixture.VR")
	scripts := filepath.Join(root, "edited")
	writeWorkspaceFile(t, source, "mission.sqm", "editor data")
	writeWorkspaceFile(t, source, "init.sqf", "old script")
	writeWorkspaceFile(t, source, "audio/intro.ogg", "mission asset")
	writeWorkspaceFile(t, scripts, "init.sqf", "new script")
	writeWorkspaceFile(t, scripts, "nested/extra.SQF", "second script")
	writeWorkspaceFile(t, scripts, "mission.sqm", "not the active mission")

	host, deps := launchFixture(t, root)
	host.bridge.Enter(bridgetest.MainMenu)
	copies := 0
	deps.NewID = func() string { copies++; return "copy" + strconv.Itoa(copies) }
	run := func(wantCode int, args ...string) string {
		t.Helper()
		output, diagnostic := runLaunchCommand(t, deps, wantCode, append(args, "--workspace-root", workspaces)...)
		if wantCode != 0 && output == "" {
			return diagnostic
		}
		return output
	}
	if got := strings.TrimSpace(run(0, "workspace", "list")); got != "[]" {
		t.Fatalf("empty workspace list: %s", got)
	}
	created := workspaceJSON[workspace.Mission](t, run(0, "workspace", "create", "lap", source))
	commands := workspaceJSON[[]workspace.Mission](t, run(0, "workspace", "list"))
	if len(commands) != 1 || commands[0] != created {
		t.Fatalf("workspace list: %+v", commands)
	}
	first := filepath.Dir(created.MissionPath)
	assertWorkspaceFile(t, first, "audio/intro.ogg", "mission asset")

	saved := workspaceJSON[workspace.Checkpoint](t, run(0, "checkpoint", "create", "lap", "before"))
	if saved.Source != "disk" || saved.RevisionSHA256 != created.RevisionSHA256 {
		t.Fatalf("checkpoint: %+v, workspace: %+v", saved, created)
	}
	checkpoints := workspaceJSON[[]workspace.Checkpoint](t, run(0, "checkpoint", "list", "lap"))
	if len(checkpoints) != 1 || checkpoints[0] != saved {
		t.Fatalf("checkpoint list: %+v", checkpoints)
	}
	run(3, "checkpoint", "create", "lap", "before")
	run(3, "workspace", "create", "lap", source)
	run(3, "sync", "lap", scripts, "init.sqf", "missing.sqf")
	run(3, "sync", "lap", scripts, "../escape.sqf")
	run(3, "sync", "lap", scripts, "AUX.sqf")
	run(3, "sync", "lap", scripts, "mission.sqm")
	assertWorkspaceFile(t, first, "init.sqf", "old script")

	// With no game running, a sync selects its new copy unasked.
	changed := workspaceJSON[copyResult](t, run(0, "sync", "lap", scripts, "init.sqf", "nested/extra.SQF"))
	if changed.MissionPath == created.MissionPath || changed.RevisionSHA256 == created.RevisionSHA256 ||
		changed.Outcome != "selected" || changed.OpenedInGame {
		t.Fatalf("sync, before=%+v, after=%+v", created, changed)
	}
	second := filepath.Dir(changed.MissionPath)
	assertWorkspaceFile(t, second, "init.sqf", "new script")
	assertWorkspaceFile(t, second, "nested/extra.SQF", "second script")
	assertWorkspaceFile(t, second, "mission.sqm", "editor data")
	assertWorkspaceFile(t, second, "audio/intro.ogg", "mission asset")
	// The game holds every file of a copy it has open, so that copy stays as it was.
	assertWorkspaceFile(t, first, "init.sqf", "old script")
	assertWorkspaceFile(t, source, "init.sqf", "old script")
	assertWorkspaceFile(t, filepath.Dir(saved.MissionPath), "init.sqf", "old script")
	repeated := workspaceJSON[copyResult](t, run(0, "sync", "lap", scripts))
	if repeated.Mission != changed.Mission {
		t.Fatalf("sync repeated: got %+v, want %+v", repeated, changed)
	}

	writeWorkspaceFile(t, scripts, "nested/additional.hpp", "included content")
	all := workspaceJSON[copyResult](t, run(0, "sync", "lap", scripts))
	if all.RevisionSHA256 == repeated.RevisionSHA256 {
		t.Fatalf("directory sync: expected a new revision, got %+v", all)
	}
	assertWorkspaceFile(t, filepath.Dir(all.MissionPath), "nested/additional.hpp", "included content")

	// A game without an answering bridge may still hold the selected copy.
	host.games = []game.Process{*startedProcess(root, 42)}
	writeWorkspaceFile(t, scripts, "init.sqf", "third script")
	if diagnostic := run(1, "sync", "lap", scripts); !strings.Contains(diagnostic, "a game is running") {
		t.Fatalf("sync beside a game that does not answer: %s", diagnostic)
	}
	if list := workspaceJSON[[]workspace.Mission](t, run(0, "workspace", "list")); list[0] != all.Mission {
		t.Fatalf("a refused sync changed the workspace: %+v", list)
	}
}

type copyResult struct {
	workspace.Mission
	Outcome      string `json:"outcome"`
	OpenedInGame bool   `json:"opened_in_game"`
	Scenario     string `json:"scenario"`
	SettlingSave *struct {
		Outcome         string `json:"outcome"`
		ContentsChanged *bool  `json:"contents_changed"`
	} `json:"settling_save"`
	Message string `json:"message"`
}

// runFrames has the fake game run frames until the test ends, as a game
// does while commands wait on it.
func runFrames(t *testing.T, host *fakeHost, deps *cli.Dependencies) {
	t.Helper()
	framesCtx, stopFrames := context.WithCancel(t.Context())
	framesDone := make(chan struct{})
	go func() {
		defer close(framesDone)
		for framesCtx.Err() == nil {
			host.bridge.Frame()
			host.bridge.Clock.Advance(time.Millisecond)
			time.Sleep(time.Millisecond)
		}
	}()
	t.Cleanup(func() { stopFrames(); <-framesDone })
	instant := deps.Clock.Sleep
	deps.Clock.Sleep = func(ctx context.Context, d time.Duration) error {
		time.Sleep(2 * time.Millisecond)
		return instant(ctx, d)
	}
}

// The player's own profile gets a link only when launch started the game
// there for a person to play, and a screenshot is looked for there. The
// game names the profile's files with the name percent-encoded.
func TestTheOwnProfileServesAPlayLaunch(t *testing.T) {
	for _, c := range []struct {
		name, profileFile string
		launch            []string
		wantCode          int
		wantDiagnostic    string
	}{
		{"play", "Arma 3/A%20Player.Arma3Profile", []string{"--play"}, 0, ""},
		{"play in an Other Profiles folder", "Arma 3 - Other Profiles/A%20Player/A%20Player.Arma3Profile", []string{"--play"}, 0, ""},
		{"own profile without play", "Arma 3/A%20Player.Arma3Profile", []string{"--own-profile"}, 1, "`launch --play --workspace` to play"},
		{"play with no profile file", "", []string{"--play"}, 1, "its folder was not found"},
	} {
		t.Run(c.name, func(t *testing.T) {
			root := t.TempDir()
			source := filepath.Join(root, "fixture.VR")
			scripts := filepath.Join(root, "edited")
			writeWorkspaceFile(t, source, "mission.sqm", "editor data")
			writeWorkspaceFile(t, scripts, "init.sqf", "new script")
			host, deps := launchFixture(t, root)
			copies := 0
			deps.NewID = func() string { copies++; return "copy" + strconv.Itoa(copies) }
			deps.Files.WriteLocked = func(string) (bool, error) { return true, nil }
			runFrames(t, host, &deps)
			own := filepath.Join(root, "documents")
			if c.profileFile != "" {
				writeWorkspaceFile(t, own, c.profileFile, "")
			}
			eden := &host.bridge.Eden
			eden.ProfileName = "A Player"
			eden.MissionsDir = filepath.Join(filepath.Dir(filepath.Join(own, c.profileFile)), "missions")
			before := listDir(t, own)

			runLaunchCommand(t, deps, 0, "workspace", "create", "lap", source)
			host.appears = startedProcess(root, bridgetest.PID)
			runLaunchCommand(t, deps, 0, append([]string{"launch", "--workspace", "lap"}, c.launch...)...)
			output, diagnostic := runLaunchCommand(t, deps, c.wantCode, "sync", "lap", scripts)
			if c.wantCode != 0 {
				if !strings.Contains(diagnostic, c.wantDiagnostic) || !reflect.DeepEqual(listDir(t, own), before) {
					t.Fatalf("sync: %s; own profile now holds %v", diagnostic, listDir(t, own))
				}
				return
			}
			synced := workspaceJSON[copyResult](t, output)
			links, err := os.ReadDir(eden.MissionsDir)
			if !synced.OpenedInGame || err != nil || len(links) != 1 || !strings.HasPrefix(links[0].Name(), "aarma-lap-") ||
				!sameFile(t, filepath.Join(eden.MissionDir, "mission.sqm"), synced.MissionPath) {
				t.Fatalf("sync: %+v; links %v, %v", synced, links, err)
			}
			eden.OnScreenshot = func(name string) bool {
				writeWorkspaceFile(t, filepath.Join(filepath.Dir(eden.MissionsDir), "Screenshots"), strings.ReplaceAll(name, `\`, "/"), fixedPNG)
				return true
			}
			shot := workspaceJSON[map[string]any](t, func() string { output, _ := runLaunchCommand(t, deps, 0, "screenshot"); return output }())
			if file, _ := shot["file"].(string); shot["outcome"] != "written" || !strings.HasPrefix(file, filepath.Dir(eden.MissionsDir)) {
				t.Fatalf("screenshot: %v", shot)
			}
		})
	}
}

func listDir(t *testing.T, dir string) []string {
	t.Helper()
	var names []string
	_ = filepath.WalkDir(dir, func(path string, _ os.DirEntry, err error) error {
		if err == nil {
			names = append(names, path)
		}
		return nil
	})
	return names
}

// A sync or a restore beside a running game has Eden open the new copy
// before the workspace selects it.
func TestSyncAndRestoreOpenTheNewCopyInEden(t *testing.T) {
	root := t.TempDir()
	source := filepath.Join(root, "fixture.VR")
	scripts := filepath.Join(root, "edited")
	writeWorkspaceFile(t, source, "mission.sqm", "editor data")
	writeWorkspaceFile(t, source, "init.sqf", "old script")
	writeWorkspaceFile(t, scripts, "init.sqf", "new script")
	host, deps := launchFixture(t, root)
	copies := 0
	deps.NewID = func() string { copies++; return "copy" + strconv.Itoa(copies) }
	locked := true
	deps.Files.WriteLocked = func(string) (bool, error) { return locked, nil }
	runFrames(t, host, &deps)
	eden := &host.bridge.Eden
	profile := filepath.Join(root, "profile")
	eden.MissionsDir = filepath.Join(profile, "Users", eden.ProfileName, "missions")
	if err := os.MkdirAll(filepath.Dir(eden.MissionsDir), 0700); err != nil {
		t.Fatal(err)
	}
	run := func(wantCode int, args ...string) string {
		t.Helper()
		output, diagnostic := runLaunchCommand(t, deps, wantCode, args...)
		if wantCode != 0 && output == "" {
			return diagnostic
		}
		return output
	}
	selected := func() workspace.Mission {
		t.Helper()
		return workspaceJSON[[]workspace.Mission](t, run(0, "workspace", "list"))[0]
	}
	created := workspaceJSON[workspace.Mission](t, run(0, "workspace", "create", "lap", source))
	run(0, "checkpoint", "create", "lap", "before")
	host.appears = startedProcess(root, bridgetest.PID)
	// Eden's first save after a load rewrites the mission with nothing
	// edited; its sourceName follows the name the copy was opened under.
	eden.OnSave = func() {
		writeWorkspaceFile(t, eden.MissionDir, "mission.sqm", "editor data from "+filepath.Base(filepath.Dir(eden.MissionDir)))
	}
	launched := run(0, "launch", "--workspace", "lap", "--profile-dir", profile)
	if !strings.Contains(launched, "settling_save: saved\nsettling_save_changed_contents: true\n") ||
		!strings.Contains(launched, "revision_sha256: "+selected().RevisionSHA256) || selected().RevisionSHA256 == created.RevisionSHA256 {
		t.Fatalf("launch did not settle the revision: %s; workspace: %+v", launched, selected())
	}
	settledAtLaunch := selected()

	if diagnostic := run(3, "edit", "1", "name", `"x"`, "--workspace", "other"); !strings.Contains(diagnostic, "other") {
		t.Fatalf("edit for a workspace that does not exist: %s", diagnostic)
	}
	run(0, "edit", "1", "name", `"alpha"`, "--workspace", "lap")
	if diagnostic := run(1, "sync", "lap", scripts); !strings.Contains(diagnostic, "not saved") || selected() != settledAtLaunch {
		t.Fatalf("sync over an unsaved editor: %s", diagnostic)
	}
	unsaved := workspaceJSON[map[string]any](t, run(1, "preview", "start", "--workspace", "lap"))
	if unsaved["revision_ran"] != "editor_unsaved" {
		t.Fatalf("preview of an unsaved editor: %v", unsaved)
	}
	run(0, "preview", "end")
	saved := workspaceJSON[map[string]any](t, run(0, "save", "--workspace", "lap"))
	if saved["revision_sha256"] != selected().RevisionSHA256 || saved["revision_sha256"] != settledAtLaunch.RevisionSHA256 {
		t.Fatalf("save: %v, workspace: %+v", saved, selected())
	}

	synced := workspaceJSON[copyResult](t, run(0, "sync", "lap", scripts))
	if !synced.OpenedInGame || synced.Outcome != "selected" || selected() != synced.Mission ||
		!sameFile(t, filepath.Join(eden.MissionDir, "mission.sqm"), synced.MissionPath) {
		t.Fatalf("sync: %+v, Eden has %s", synced, eden.MissionDir)
	}
	if synced.SettlingSave == nil || synced.SettlingSave.Outcome != "saved" || !*synced.SettlingSave.ContentsChanged {
		t.Fatalf("sync did not settle the revision: %+v", synced.SettlingSave)
	}
	assertWorkspaceFile(t, filepath.Dir(created.MissionPath), "init.sqf", "old script")
	assertWorkspaceFile(t, eden.MissionDir, "init.sqf", "new script")
	ran := workspaceJSON[map[string]any](t, run(0, "preview", "start", "--workspace", "lap"))
	if ran["revision_ran"] != "confirmed" || ran["revision_sha256"] != synced.RevisionSHA256 {
		t.Fatalf("preview: %v", ran)
	}
	run(0, "preview", "end")
	// An addon that cannot say which request started a preview.
	for _, op := range protocol.Operations {
		if op.Name != protocol.PreviewOrigin.Name {
			host.bridge.Capabilities = append(host.bridge.Capabilities, op.Capability)
		}
	}
	if unnamed := workspaceJSON[map[string]any](t, run(1, "preview", "start", "--workspace", "lap")); unnamed["revision_ran"] != "unknown" || unnamed["preview_origin"] != "unknown" {
		t.Fatalf("preview on an addon that does not report a preview's origin: %v", unnamed)
	}
	host.bridge.Capabilities = nil
	run(0, "preview", "end")
	locked = false
	if unheld := workspaceJSON[map[string]any](t, run(1, "preview", "start", "--workspace", "lap")); unheld["revision_ran"] != "unknown" {
		t.Fatalf("preview of a file the game does not hold: %v", unheld)
	}
	run(0, "preview", "end")

	// The editor accepts the open and never loads it.
	eden.OpenStalls = true
	stalled := workspaceJSON[copyResult](t, run(4, "restore", "lap", "before", "--timeout", "2s"))
	if stalled.Outcome != "indeterminate" || selected() != synced.Mission {
		t.Fatalf("restore the editor never loaded: %+v", stalled)
	}
	assertWorkspaceFile(t, filepath.Dir(stalled.MissionPath), "init.sqf", "old script")
	eden.OpenStalls = false

	restored := workspaceJSON[copyResult](t, run(0, "restore", "lap", "before"))
	if !restored.OpenedInGame || restored.SettlingSave == nil || restored.SettlingSave.Outcome != "saved" ||
		restored.RevisionSHA256 == created.RevisionSHA256 || selected() != restored.Mission ||
		!sameFile(t, filepath.Join(eden.MissionDir, "mission.sqm"), restored.MissionPath) {
		t.Fatalf("restore: %+v, Eden has %s", restored, eden.MissionDir)
	}
	links, err := os.ReadDir(eden.MissionsDir)
	if err != nil || len(links) != 1 {
		t.Fatalf("links left in the missions folder: %v, %v", links, err)
	}

	// An addon from before the guard would ignore it, so a guarded command
	// refuses before sending anything; the plain command still works.
	for _, op := range protocol.Operations {
		if op.Name != protocol.EdenState.Name && op.Name != protocol.EdenOpenMission.Name {
			host.bridge.Capabilities = append(host.bridge.Capabilities, op.Capability)
		}
	}
	if diagnostic := run(3, "edit", "1", "name", `"beta"`, "--workspace", "lap"); !strings.Contains(diagnostic, "eden_state") {
		t.Fatalf("guarded edit against an addon without the guard: %s", diagnostic)
	}
	if name := eden.Entities[bridgetest.FixtureEntityID]["name"].Text; name != "alpha" {
		t.Fatalf("a refused edit changed the name to %q", name)
	}
	entityWrites := [][]string{
		{"place", "B_Soldier_F", "[4100,4100,0]"},
		{"delete", "1"},
		{"group", "2", "1"},
		{"waypoint", "add", "0", "Move", "[4100,4150,0]"},
	}
	unchanged := func(when string, wantCode int, wantText string) {
		t.Helper()
		before := eden.Rows()
		for _, write := range entityWrites {
			diagnostic := run(wantCode, append(write, "--workspace", "lap")...)
			if !strings.Contains(diagnostic, wantText) || !reflect.DeepEqual(eden.Rows(), before) {
				t.Fatalf("%s %s: %s", write[0], when, diagnostic)
			}
		}
	}
	unchanged("against an addon without the guard", 3, "eden_state")
	run(0, "edit", "1", "name", `"alpha"`)
	host.bridge.Capabilities = nil

	host.bridge.Open(filepath.Join(root, "fixture.VR"))
	if diagnostic := run(1, "restore", "lap", "before"); !strings.Contains(diagnostic, "no copy of workspace") || selected() != restored.Mission {
		t.Fatalf("restore while Eden has another mission open: %s", diagnostic)
	}
	if diagnostic := run(1, "edit", "1", "name", `"x"`, "--workspace", "lap"); !strings.Contains(diagnostic, "not workspace") {
		t.Fatalf("edit while Eden has another mission open: %s", diagnostic)
	}
	if diagnostic := run(1, "save", "--workspace", "lap"); !strings.Contains(diagnostic, "not workspace") {
		t.Fatalf("save while Eden has another mission open: %s", diagnostic)
	}
	unchanged("while Eden has another mission open", 1, "not workspace")
}

func sameFile(t *testing.T, a, b string) bool {
	t.Helper()
	first, err := os.Stat(a)
	second, secondErr := os.Stat(b)
	return err == nil && secondErr == nil && os.SameFile(first, second)
}

func workspaceJSON[T any](t *testing.T, output string) T {
	t.Helper()
	var value T
	if err := json.Unmarshal([]byte(output), &value); err != nil {
		t.Fatalf("cannot read command JSON %q: %v", output, err)
	}
	return value
}

func writeWorkspaceFile(t *testing.T, root, name, body string) {
	t.Helper()
	full := filepath.Join(root, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(full), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
}

func assertWorkspaceFile(t *testing.T, root, name, want string) {
	t.Helper()
	got, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(name)))
	if err != nil || string(got) != want {
		t.Fatalf("read %q: got %q, want %q, err %v", name, got, want, err)
	}
}

func TestWorkspaceNewStartsFromAGeneratedMission(t *testing.T) {
	root := t.TempDir()
	host, deps := launchFixture(t, root)
	workspaces := filepath.Join(root, "workspaces")
	run := func(wantCode int, args ...string) (string, string) {
		t.Helper()
		return runLaunchCommand(t, deps, wantCode, append(args, "--workspace-root", workspaces)...)
	}
	type newResult struct {
		workspace.Mission
		World              string     `json:"world"`
		PlayerClass        string     `json:"player_class"`
		PlayerPositionASLM [3]float64 `json:"player_position_asl_m"`
		Notes              []string   `json:"notes"`
	}

	output, _ := run(0, "workspace", "new", "demo", "VR")
	created := workspaceJSON[newResult](t, output)
	if created.World != "VR" || created.PlayerClass != "B_Soldier_F" ||
		created.PlayerPositionASLM != [3]float64{4000, 4000, 5} || len(created.Notes) == 0 {
		t.Fatalf("workspace new: %+v", created)
	}
	if folder := filepath.Base(filepath.Dir(created.MissionPath)); folder != "demo.VR" {
		t.Fatalf("mission folder %q, want demo.VR as Eden names it", folder)
	}
	entries, err := os.ReadDir(filepath.Dir(created.MissionPath))
	if err != nil || len(entries) != 1 || entries[0].Name() != "mission.sqm" {
		t.Fatalf("the new mission folder should hold only mission.sqm: %v, %v", entries, err)
	}
	sqm, err := os.ReadFile(created.MissionPath)
	if err != nil || !strings.Contains(string(sqm), "position[]={4000,5,4000};") || !strings.Contains(string(sqm), `sourceName="demo";`) {
		t.Fatalf("generated mission.sqm: %s, %v", sqm, err)
	}
	output, _ = run(0, "workspace", "list")
	if list := workspaceJSON[[]workspace.Mission](t, output); len(list) != 1 || list[0] != created.Mission {
		t.Fatalf("workspace list: %+v, want %+v", list, created.Mission)
	}
	output, _ = run(0, "checkpoint", "create", "demo", "generated")
	if saved := workspaceJSON[workspace.Checkpoint](t, output); saved.RevisionSHA256 != created.RevisionSHA256 {
		t.Fatalf("checkpoint of the generated mission: %+v", saved)
	}

	output, _ = run(0, "workspace", "new", "hill", "Stratis", "--player-position-asl-m", "[1800.5,5600,12]")
	placed := workspaceJSON[newResult](t, output)
	sqm, err = os.ReadFile(placed.MissionPath)
	if err != nil || !strings.Contains(string(sqm), "position[]={1800.5,12,5600};") {
		t.Fatalf("mission.sqm orders a position as east, height, north: %s, %v", sqm, err)
	}

	_, diagnostic := run(3, "workspace", "new", "demo", "VR")
	if !strings.Contains(diagnostic, "already exists") {
		t.Fatalf("a second workspace under one name: %s", diagnostic)
	}
	for _, args := range [][]string{
		{"workspace", "new", "bad", "VR.Stratis"},
		{"workspace", "new", "bad", "VR", "--player-position-asl-m", "[1,2]"},
		{"workspace", "new", "bad", "VR", "--player-position-asl-m", `["a",2,3]`},
		{"workspace", "new", "bad", "VR", "--player-position-asl-m", "[4000,4000,null]"},
	} {
		run(2, args...)
	}
	run(3, "workspace", "new", "Bad Name", "VR")
	output, _ = run(0, "workspace", "list")
	if list := workspaceJSON[[]workspace.Mission](t, output); len(list) != 2 {
		t.Fatalf("refused commands left workspaces behind: %+v", list)
	}

	// Launch admits the generated mission as it does any workspace's: an
	// already-running game is the first check after admission.
	host.games = []game.Process{*startedProcess(root, 42)}
	if _, diagnostic := run(1, "launch", "--workspace", "demo"); !strings.Contains(diagnostic, "a game is already running") {
		t.Fatalf("launch refused the generated mission before reaching the host: %s", diagnostic)
	}
}
