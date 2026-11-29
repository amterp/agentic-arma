package cli_test

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/amterp/agentic-arma/internal/bridge/bridgetest"
	"github.com/amterp/agentic-arma/internal/cli"
	"github.com/amterp/agentic-arma/internal/game"
	"github.com/amterp/agentic-arma/internal/winfs"
	"github.com/amterp/agentic-arma/internal/workspace"
	snap "github.com/amterp/go-snap"
)

func TestPruneOutput(t *testing.T) {
	suite := snap.Suite{
		Outputs: []snap.Output{{Name: "PREVIEW"}, {Name: "APPLY"}},
		Run: func(t *testing.T, c *snap.Case) {
			f := newPruneFixture(t)
			f.create()
			f.run(0, "sync", "lap", f.scripts)
			normalize := func(output string) string {
				output = strings.ReplaceAll(output, `\\`, "/")
				return strings.ReplaceAll(output, filepath.ToSlash(f.root), "<ROOT>")
			}
			c.Out("PREVIEW", normalize(f.run(0, "workspace", "prune", "lap")))
			c.Out("APPLY", normalize(f.run(0, "workspace", "prune", "lap", "--apply")))
		},
	}
	snap.Run(t, "testdata/prune", &suite)
}

type pruneFixture struct {
	t       *testing.T
	root    string
	deps    cli.Dependencies
	host    *fakeHost
	source  string
	scripts string
}

func newPruneFixture(t *testing.T) pruneFixture {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	host, deps := launchFixture(t, root)
	host.bridge.Enter(bridgetest.MainMenu)
	count := 0
	deps.NewID = func() string { count++; return "test" + strconv.Itoa(count) }
	f := pruneFixture{t, root, deps, host, filepath.Join(root, "fixture.VR"), filepath.Join(root, "scripts")}
	writeWorkspaceFile(t, f.source, "mission.sqm", "original mission")
	writeWorkspaceFile(t, f.source, "init.sqf", "initial script")
	writeWorkspaceFile(t, f.source, "audio/clip.ogg", "asset")
	writeWorkspaceFile(t, f.scripts, "init.sqf", "edited script")
	return f
}

func (f pruneFixture) run(code int, args ...string) string {
	f.t.Helper()
	output, _ := runLaunchCommand(f.t, f.deps, code, args...)
	return output
}

func (f pruneFixture) create() workspace.Mission {
	f.t.Helper()
	return workspaceJSON[workspace.Mission](f.t, f.run(0, "workspace", "create", "lap", f.source))
}

func (f pruneFixture) prune(code int, args ...string) workspace.PruneResult {
	f.t.Helper()
	return workspaceJSON[workspace.PruneResult](f.t,
		f.run(code, append([]string{"workspace", "prune", "lap"}, args...)...))
}

func (f pruneFixture) link(profile, name, mission string) string {
	f.t.Helper()
	missions := filepath.Join(profile, "Users", "editor", "missions")
	if err := os.MkdirAll(missions, 0700); err != nil {
		f.t.Fatal(err)
	}
	link := filepath.Join(missions, name)
	if err := winfs.Link(link, filepath.Dir(mission)); err != nil {
		f.t.Fatal(err)
	}
	return link
}

// ownLink links a mission from a missions folder of the player's own
// profile, which has no Users folder.
func (f pruneFixture) ownLink(profile, name, mission string) string {
	f.t.Helper()
	missions := filepath.Join(profile, "missions")
	if err := os.MkdirAll(missions, 0700); err != nil {
		f.t.Fatal(err)
	}
	link := filepath.Join(missions, name)
	if err := winfs.Link(link, filepath.Dir(mission)); err != nil {
		f.t.Fatal(err)
	}
	return link
}

func pruneOutcome(t *testing.T, result workspace.PruneResult, id, want string) workspace.PruneCopy {
	t.Helper()
	for _, row := range result.Copies {
		if row.ID == id {
			if row.Outcome != want {
				t.Fatalf("copy %s: got %+v, want %s", id, row, want)
			}
			return row
		}
	}
	t.Fatalf("copy %s missing from %+v", id, result)
	return workspace.PruneCopy{}
}

func requireAbsent(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Lstat(path); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("want %q absent, got %v", path, err)
	}
}

func TestPrunePreservesUniqueSavedWork(t *testing.T) {
	f := newPruneFixture(t)
	created := f.create()
	checkpoint := workspaceJSON[workspace.Checkpoint](t, f.run(0, "checkpoint", "create", "lap", "baseline"))
	firstSync := workspaceJSON[copyResult](t, f.run(0, "sync", "lap", f.scripts))
	writeWorkspaceFile(t, filepath.Dir(firstSync.MissionPath), "mission.sqm", "only saved here")
	restored := workspaceJSON[copyResult](t, f.run(0, "restore", "lap", "baseline"))
	writeWorkspaceFile(t, filepath.Dir(restored.MissionPath), "mission.sqm", "selected mission")

	copies := filepath.Dir(filepath.Dir(filepath.Dir(created.MissionPath)))
	legacy := filepath.Join(copies, "copy-legacy", "fixture.VR")
	writeWorkspaceFile(t, legacy, "mission.sqm", "legacy mission")
	writeWorkspaceFile(t, f.scripts, "init.sqf", "another edit")
	stage := func(id string) workspace.Mission {
		t.Helper()
		store := workspace.Store{RootDir: filepath.Join(f.root, "local", "aarma", "workspaces"), NewID: func() string { return id }}
		mission, err := store.Sync(t.Context(), "lap", f.scripts, nil, func(context.Context, workspace.Candidate) error {
			return errors.New("Eden's open was not confirmed")
		})
		if err == nil || mission.MissionPath == "" {
			t.Fatalf("expected an indeterminate stage, got %+v, %v", mission, err)
		}
		return mission
	}
	unchanged, savedStage := stage("staged"), stage("saved-stage")
	writeWorkspaceFile(t, filepath.Dir(savedStage.MissionPath), "mission.sqm", "saved after the stage opened")

	preview := f.prune(0)
	baseline := pruneOutcome(t, preview, "test1", "would_remove")
	staged := pruneOutcome(t, preview, "staged", "would_remove")
	pruneOutcome(t, preview, "test2", "kept")
	pruneOutcome(t, preview, "legacy", "kept")
	stageRow := pruneOutcome(t, preview, "saved-stage", "kept")
	if !preview.DryRun || stageRow.RevisionSHA256 == savedStage.RevisionSHA256 ||
		baseline.MatchesSelected || len(baseline.CheckpointNames) != 1 || baseline.CheckpointNames[0] != "baseline" ||
		preview.EligibleBytes != baseline.SizeBytes+staged.SizeBytes || preview.ReclaimedBytes != 0 {
		t.Fatalf("preview: %+v", preview)
	}
	assertWorkspaceFile(t, filepath.Dir(unchanged.MissionPath), "init.sqf", "another edit")

	applied := f.prune(0, "--apply")
	pruneOutcome(t, applied, "staged", "removed")
	pruneOutcome(t, applied, "test1", "removed")
	if applied.DryRun || applied.ReclaimedBytes != preview.EligibleBytes {
		t.Fatalf("apply: %+v", applied)
	}
	requireAbsent(t, filepath.Dir(filepath.Dir(unchanged.MissionPath)))
	requireAbsent(t, filepath.Dir(filepath.Dir(created.MissionPath)))
	assertWorkspaceFile(t, filepath.Dir(savedStage.MissionPath), "mission.sqm", "saved after the stage opened")
	assertWorkspaceFile(t, filepath.Dir(firstSync.MissionPath), "mission.sqm", "only saved here")
	assertWorkspaceFile(t, legacy, "mission.sqm", "legacy mission")

	named := f.prune(0, "--apply", "--copy", "test2", "--copy", "test3")
	pruneOutcome(t, named, "test2", "removed")
	pruneOutcome(t, named, "test3", "kept")
	if len(named.Copies) != 2 {
		t.Fatalf("named apply considered other copies: %+v", named)
	}
	assertWorkspaceFile(t, filepath.Dir(restored.MissionPath), "mission.sqm", "selected mission")
	assertWorkspaceFile(t, filepath.Dir(checkpoint.MissionPath), "mission.sqm", "original mission")
	assertWorkspaceFile(t, f.source, "init.sqf", "initial script")
}

func TestPruneKeepsLinkedCopiesUntilGameExits(t *testing.T) {
	f := newPruneFixture(t)
	created := f.create()
	f.run(0, "sync", "lap", f.scripts)
	profile := filepath.Join(f.root, "managed profile")
	oldLink := f.link(profile, "old.VR", created.MissionPath)
	unrelated := f.link(profile, "aarma-lap-unrelated.VR", filepath.Join(f.source, "mission.sqm"))
	own := filepath.Join(f.root, "documents", "Arma 3")
	ownLink := f.ownLink(own, "aarma-lap-own.VR", created.MissionPath)
	otherProfileLink := f.ownLink(filepath.Join(f.root, "documents", "Arma 3 - Other Profiles", "Second"), "aarma-lap-second.VR", created.MissionPath)
	playersLink := f.ownLink(own, "own.VR", created.MissionPath)
	f.host.appears = startedProcess(f.root, 42)
	f.run(0, "launch", "--profile-dir", profile)
	pruneOutcome(t, f.prune(0, "--apply"), "test1", "held")
	assertWorkspaceFile(t, oldLink, "mission.sqm", "original mission")

	f.host.appears = nil
	pruneOutcome(t, f.prune(0, "--apply"), "test1", "removed")
	requireAbsent(t, oldLink)
	assertWorkspaceFile(t, unrelated, "mission.sqm", "original mission")
	requireAbsent(t, ownLink)
	requireAbsent(t, otherProfileLink)
	if _, err := os.Lstat(playersLink); err != nil {
		t.Fatalf("prune removed a link of the player's own in their profile: %v", err)
	}
}

func TestPruneKeepsCopiesForAnUntrackedGame(t *testing.T) {
	f := newPruneFixture(t)
	created := f.create()
	f.run(0, "sync", "lap", f.scripts)
	f.host.games = []game.Process{*startedProcess(f.root, 42)}
	pruneOutcome(t, f.prune(0, "--apply", "--copy", "test1"), "test1", "held")
	assertWorkspaceFile(t, filepath.Dir(created.MissionPath), "mission.sqm", "original mission")
}

type pruneProcessHost struct {
	game.Host
	duringScan func() ([]game.Process, error)
	locked     bool
}

func (h *pruneProcessHost) Lock(ctx context.Context) (func(), error) {
	unlock, err := h.Host.Lock(ctx)
	if err != nil {
		return nil, err
	}
	h.locked = true
	return func() {
		unlock()
		h.locked = false
	}, nil
}

func (h *pruneProcessHost) Processes(context.Context) ([]game.Process, error) {
	return h.duringScan()
}

func makeSelectedDuplicate(t *testing.T, mission workspace.Mission) string {
	t.Helper()
	copies := filepath.Dir(filepath.Dir(filepath.Dir(mission.MissionPath)))
	duplicate := filepath.Join(copies, "copy-duplicate", "fixture.VR")
	writeWorkspaceFile(t, duplicate, "mission.sqm", "original mission")
	writeWorkspaceFile(t, duplicate, "init.sqf", "initial script")
	writeWorkspaceFile(t, duplicate, "audio/clip.ogg", "asset")
	return duplicate
}

func TestPruneRevalidatesSelectedProofUnderLaunchLock(t *testing.T) {
	f := newPruneFixture(t)
	selected := f.create()
	duplicate := makeSelectedDuplicate(t, selected)
	preview := pruneOutcome(t, f.prune(0), "duplicate", "would_remove")
	if !preview.MatchesSelected {
		t.Fatalf("fixture is not a duplicate: %+v", preview)
	}

	host := &pruneProcessHost{Host: f.host}
	host.duringScan = func() ([]game.Process, error) {
		if !host.locked {
			t.Fatal("apply checked the game before excluding launches")
		}
		writeWorkspaceFile(t, filepath.Dir(selected.MissionPath), "mission.sqm", "new save")
		return nil, nil
	}
	f.deps.Game = host
	kept := pruneOutcome(t, f.prune(0, "--apply"), "duplicate", "kept")
	if kept.MatchesSelected || host.locked {
		t.Fatalf("apply kept stale proof or the launch lock: %+v, locked=%t", kept, host.locked)
	}
	assertWorkspaceFile(t, duplicate, "mission.sqm", "original mission")

	f.deps.Game = f.host
	writeWorkspaceFile(t, filepath.Dir(selected.MissionPath), "mission.sqm", "original mission")
	pruneOutcome(t, f.prune(0, "--apply"), "duplicate", "removed")
	requireAbsent(t, duplicate)
}

func TestPruneKeepsSelectedDuplicateWhileEdenCanSave(t *testing.T) {
	f := newPruneFixture(t)
	selected := f.create()
	duplicate := makeSelectedDuplicate(t, selected)
	f.host.appears = startedProcess(f.root, 42)
	f.run(0, "launch")
	kept := pruneOutcome(t, f.prune(0, "--apply"), "duplicate", "kept")
	if !kept.MatchesSelected {
		t.Fatalf("expected an equal but writable selected revision: %+v", kept)
	}
	assertWorkspaceFile(t, duplicate, "mission.sqm", "original mission")
}

func TestPruneChecksForNewGameBeforeEachRemoval(t *testing.T) {
	f := newPruneFixture(t)
	f.create()
	second := workspaceJSON[copyResult](t, f.run(0, "sync", "lap", f.scripts))
	writeWorkspaceFile(t, f.scripts, "init.sqf", "third version")
	f.run(0, "sync", "lap", f.scripts)

	host := &pruneProcessHost{Host: f.host}
	scans := 0
	host.duringScan = func() ([]game.Process, error) {
		scans++
		if scans == 1 {
			return nil, nil
		}
		return []game.Process{*startedProcess(f.root, 42)}, nil
	}
	f.deps.Game = host
	applied := f.prune(0, "--apply")
	pruneOutcome(t, applied, "test1", "removed")
	pruneOutcome(t, applied, "test2", "held")
	assertWorkspaceFile(t, filepath.Dir(second.MissionPath), "init.sqf", "edited script")
}

func TestPruneKeepsCopiesReachableThroughRedirectedUsers(t *testing.T) {
	f := newPruneFixture(t)
	created := f.create()
	f.run(0, "sync", "lap", f.scripts)
	profile := filepath.Join(f.root, "managed profile")
	other := filepath.Join(f.root, "outside the profile")
	link := f.link(other, "old.VR", created.MissionPath)
	if err := os.MkdirAll(filepath.Join(profile, "Users"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := winfs.Link(filepath.Join(profile, "Users", "editor"), filepath.Dir(filepath.Dir(link))); err != nil {
		t.Fatal(err)
	}
	f.host.appears = startedProcess(f.root, 42)
	f.run(0, "launch", "--profile-dir", profile)
	pruneOutcome(t, f.prune(0, "--apply"), "test1", "held")
	assertWorkspaceFile(t, link, "mission.sqm", "original mission")
}

func TestPruneRejectsRedirectedProfileAncestors(t *testing.T) {
	f := newPruneFixture(t)
	created := f.create()
	f.run(0, "sync", "lap", f.scripts)
	parent := filepath.Join(f.root, "profile storage")
	profile := filepath.Join(parent, "profile")
	f.host.appears = startedProcess(f.root, 42)
	f.run(0, "launch", "--profile-dir", profile)
	f.host.appears = nil
	if err := os.Rename(parent, filepath.Join(f.root, "old profile storage")); err != nil {
		t.Fatal(err)
	}
	other := filepath.Join(f.root, "outside storage")
	link := f.link(filepath.Join(other, "profile"), "old.VR", created.MissionPath)
	if err := winfs.Link(parent, other); err != nil {
		t.Fatal(err)
	}
	pruneOutcome(t, f.prune(1, "--apply"), "test1", "error")
	assertWorkspaceFile(t, link, "mission.sqm", "original mission")
}

func TestPruneFindsJunctionsInThePlayProfile(t *testing.T) {
	f := newPruneFixture(t)
	created := f.create()
	f.run(0, "sync", "lap", f.scripts)
	playLink := f.link(filepath.Join(f.root, "local", "aarma", "play-profile"), "old.VR", created.MissionPath)
	f.host.appears = startedProcess(f.root, 42)
	f.run(0, "launch", "--profile-dir", filepath.Join(f.root, "agent profile"))
	f.host.appears = nil
	pruneOutcome(t, f.prune(0, "--apply"), "test1", "removed")
	requireAbsent(t, playLink)
}

func TestPruneRetriesAnInterruptedJunctionRemoval(t *testing.T) {
	f := newPruneFixture(t)
	created := f.create()
	f.run(0, "sync", "lap", f.scripts)
	oldLink := f.link(filepath.Join(f.root, "local", "aarma", "profile"), "old.VR", created.MissionPath)
	f.deps.Files = cli.FileSystem{Link: winfs.Link, Unlink: func(string) error { return errors.New("temporarily denied") }}
	failure := f.prune(1, "--apply")
	row := pruneOutcome(t, failure, "test1", "error")
	if failure.ReclaimedBytes == 0 || row.Path == filepath.Dir(filepath.Dir(created.MissionPath)) {
		t.Fatalf("prune did not report the remaining directory and removed files: %+v", failure)
	}
	if _, err := os.Lstat(oldLink); err != nil {
		t.Fatalf("prune hid the junction failure: %v", err)
	}
	requireAbsent(t, filepath.Dir(filepath.Dir(created.MissionPath)))

	f.deps.Files = cli.FileSystem{}
	pruneOutcome(t, f.prune(0), "test1", "would_remove")
	pruneOutcome(t, f.prune(0, "--apply"), "test1", "removed")
	requireAbsent(t, oldLink)
	requireAbsent(t, row.Path)
}

func TestPruneKeepsUnexpectedCopyTrees(t *testing.T) {
	f := newPruneFixture(t)
	created := f.create()
	f.run(0, "sync", "lap", f.scripts)
	mission := filepath.Dir(created.MissionPath)
	outside := filepath.Join(f.root, "elsewhere")
	writeWorkspaceFile(t, outside, "keep.txt", "outside the workspace")
	if err := winfs.Link(filepath.Join(mission, "redirected"), outside); err != nil {
		t.Fatal(err)
	}
	pruneOutcome(t, f.prune(1, "--apply", "--copy", "test1"), "test1", "error")
	assertWorkspaceFile(t, outside, "keep.txt", "outside the workspace")
	assertWorkspaceFile(t, mission, "mission.sqm", "original mission")
}
