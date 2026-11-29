package workspace_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/amterp/agentic-arma/internal/workspace"
)

func opened(context.Context, workspace.Candidate) error { return nil }

func TestRestoreSelectsOnlyAnOpenedCheckpoint(t *testing.T) {
	store, source, scripts := fixture(t)
	original, err := store.Create(t.Context(), "mission", source)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Checkpoint(t.Context(), "mission", "wrong", "stale"); err == nil {
		t.Fatal("unexpected checkpoint of a stale revision")
	}
	saved, err := store.Checkpoint(t.Context(), "mission", "save", original.RevisionSHA256)
	if err != nil {
		t.Fatal(err)
	}
	edited, err := store.Sync(t.Context(), "mission", scripts, nil, opened)
	if err != nil {
		t.Fatal(err)
	}
	unconfirmed, err := store.Restore(t.Context(), "mission", "save", func(context.Context, workspace.Candidate) error {
		return errors.New("no confirmation")
	})
	if err == nil {
		t.Fatal("unexpected selection without confirmation")
	}
	if _, err := os.Stat(unconfirmed.MissionPath); err != nil {
		t.Fatalf("a copy the editor may hold was removed: %v", err)
	}
	assertActive(t, store, edited)

	refused := ""
	_, err = store.Restore(t.Context(), "mission", "save", func(_ context.Context, candidate workspace.Candidate) error {
		refused = candidate.MissionPath
		return &workspace.NotOpened{Err: errors.New("the game refused")}
	})
	if _, statErr := os.Stat(refused); err == nil || !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("a copy no editor opened was kept: %v, %v", err, statErr)
	}
	assertActive(t, store, edited)

	restored, err := store.Restore(t.Context(), "mission", "save", func(_ context.Context, candidate workspace.Candidate) error {
		if candidate.RevisionSHA256 != saved.RevisionSHA256 || candidate.MissionPath == saved.MissionPath {
			return fmt.Errorf("wrong candidate: %+v", candidate)
		}
		for _, held := range []string{candidate.MissionPath, edited.MissionPath, original.MissionPath, unconfirmed.MissionPath} {
			if !slices.Contains(candidate.Copies, held) {
				return fmt.Errorf("copies %v lack %s", candidate.Copies, held)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	assertActive(t, store, restored)
	if _, err := os.Stat(edited.MissionPath); err != nil {
		t.Fatalf("previous mission was removed: %v", err)
	}
	if err := os.WriteFile(saved.MissionPath, []byte("changed checkpoint"), 0600); err != nil {
		t.Fatal(err)
	}
	_, err = store.Restore(t.Context(), "mission", "save", func(context.Context, workspace.Candidate) error {
		t.Fatal("opened a tampered checkpoint")
		return nil
	})
	if err == nil {
		t.Fatal("tampered checkpoint accepted")
	}
	assertActive(t, store, restored)
}

func TestSyncMakesANewCopyAndLeavesTheOpenOneAlone(t *testing.T) {
	store, source, scripts := fixture(t)
	original, err := store.Create(t.Context(), "mission", source)
	if err != nil {
		t.Fatal(err)
	}
	synced, err := store.Sync(t.Context(), "mission", scripts, nil, opened)
	if err != nil {
		t.Fatal(err)
	}
	if synced.MissionPath == original.MissionPath || synced.RevisionSHA256 == original.RevisionSHA256 {
		t.Fatalf("sync did not make a new copy: %+v", synced)
	}
	assertActive(t, store, synced)
	if body, err := os.ReadFile(filepath.Join(filepath.Dir(original.MissionPath), "init.sqf")); err != nil || string(body) != "old script" {
		t.Fatalf("the copy the editor held was changed: %q, %v", body, err)
	}
	if body, err := os.ReadFile(filepath.Join(filepath.Dir(synced.MissionPath), "init.sqf")); err != nil || string(body) != "new script" {
		t.Fatalf("new copy: %q, %v", body, err)
	}
	again, err := store.Sync(t.Context(), "mission", scripts, nil, func(context.Context, workspace.Candidate) error {
		t.Fatal("asked the editor to open a copy that changes nothing")
		return nil
	})
	if err != nil || again != synced {
		t.Fatalf("a sync that changes nothing: %+v, %v", again, err)
	}

	if err := os.WriteFile(filepath.Join(scripts, "init.sqf"), []byte("third script"), 0600); err != nil {
		t.Fatal(err)
	}
	canceled, cancel := context.WithCancel(t.Context())
	held, err := store.Sync(canceled, "mission", scripts, nil, func(context.Context, workspace.Candidate) error {
		cancel()
		return nil
	})
	var unselected *workspace.NotSelected
	if !errors.As(err, &unselected) || unselected.Candidate != held.MissionPath || unselected.Selected != synced.MissionPath {
		t.Fatalf("selection failing after the editor opened the copy: %+v, %v", held, err)
	}
	if _, err := os.Stat(held.MissionPath); err != nil {
		t.Fatalf("the copy the editor holds was removed: %v", err)
	}
	assertActive(t, store, synced)
}

// An editor save that lands while the new copy is being made would be left
// behind in the old copy, so the caller can check for one before it asks
// the editor to open the new copy.
func TestSyncNoticesASaveMadeWhileTheCopyWasStaged(t *testing.T) {
	store, source, scripts := fixture(t)
	original, err := store.Create(t.Context(), "mission", source)
	if err != nil {
		t.Fatal(err)
	}
	_, err = store.Sync(t.Context(), "mission", scripts, nil, func(ctx context.Context, candidate workspace.Candidate) error {
		if err := candidate.SourceUnchanged(ctx); err != nil {
			t.Fatalf("nothing changed yet: %v", err)
		}
		if err := os.WriteFile(original.MissionPath, []byte("saved by the editor"), 0600); err != nil {
			t.Fatal(err)
		}
		if err := candidate.SourceUnchanged(ctx); err != nil {
			return &workspace.NotOpened{Err: err}
		}
		return nil
	})
	if err == nil {
		t.Fatal("selected a copy made before the editor's save")
	}
	if active, err := store.Active(t.Context(), "mission"); err != nil || active.MissionPath != original.MissionPath {
		t.Fatalf("the workspace moved off the saved copy: %+v, %v", active.Mission, err)
	} else {
		active.Close()
	}
}

func TestWorkspaceRejectsLinksAndCancellation(t *testing.T) {
	store, source, _ := fixture(t)
	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := store.Create(canceled, "mission", source); !errors.Is(err, context.Canceled) {
		t.Fatalf("copy after cancellation: %v", err)
	}
	if list, err := store.List(t.Context()); err != nil || len(list) != 0 {
		t.Fatalf("canceled workspace still visible: %v, %v", list, err)
	}
	link := filepath.Join(source, "link.sqf")
	if err := os.Symlink(filepath.Join(source, "mission.sqm"), link); err != nil {
		t.Skipf("file symlinks unavailable: %v", err)
	}
	if _, err := store.Create(t.Context(), "mission", source); err == nil {
		t.Fatal("copied an input tree with a symlink")
	}
}

func fixture(t *testing.T) (workspace.Store, string, string) {
	t.Helper()
	dir := t.TempDir()
	source := filepath.Join(dir, "mission.VR")
	scripts := filepath.Join(dir, "scripts")
	for path, data := range map[string]string{
		filepath.Join(source, "mission.sqm"): "fixture",
		filepath.Join(source, "init.sqf"):    "old script",
		filepath.Join(scripts, "init.sqf"):   "new script",
	} {
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	count := 0
	return workspace.Store{RootDir: filepath.Join(dir, "workspaces"), NewID: func() string {
		count++
		return strconv.Itoa(count)
	}}, source, scripts
}

func assertActive(t *testing.T, store workspace.Store, expected workspace.Mission) {
	t.Helper()
	mission, err := store.Active(t.Context(), expected.Workspace)
	if err != nil {
		t.Fatal(err)
	}
	defer mission.Close()
	if mission.Mission != expected {
		t.Fatalf("active mission: got %+v, want %+v", mission.Mission, expected)
	}
}

func TestSyncInstallsSoundAndConversationFiles(t *testing.T) {
	store, source, staging := fixture(t)
	if _, err := store.Create(t.Context(), "mission", source); err != nil {
		t.Fatal(err)
	}
	wav := []byte("RIFF\r\n\x00\x01binary")
	files := map[string][]byte{
		"sound/dialogue/m01/order.wav": wav,
		"dialogue/m01.bikb":            []byte("class Sentences {};\n"),
		"dialogue/m01.json":            []byte("{}"),
	}
	for name, data := range files {
		path := filepath.Join(staging, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	synced, err := store.Sync(t.Context(), "mission", staging, nil, opened)
	if err != nil {
		t.Fatal(err)
	}
	mission := filepath.Dir(synced.MissionPath)
	if got, err := os.ReadFile(filepath.Join(mission, "sound", "dialogue", "m01", "order.wav")); err != nil || string(got) != string(wav) {
		t.Errorf("the sound was not installed byte for byte: %q, %v", got, err)
	}
	if _, err := os.Stat(filepath.Join(mission, "dialogue", "m01.bikb")); err != nil {
		t.Errorf("the conversation file was not installed: %v", err)
	}
	if _, err := os.Stat(filepath.Join(mission, "dialogue", "m01.json")); !os.IsNotExist(err) {
		t.Errorf("the manifest, which the game never reads, was installed: %v", err)
	}
	if _, err := store.Sync(t.Context(), "mission", staging, []string{"dialogue/m01.json"}, opened); err == nil || !strings.Contains(err.Error(), "sounds (.ogg, .wss, .wav)") {
		t.Errorf("a file sync does not install gave %v", err)
	}
	big := filepath.Join(staging, "sound", "big.ogg")
	if err := os.WriteFile(big, make([]byte, workspace.MaxAssetBytes+1), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Sync(t.Context(), "mission", staging, []string{"sound/big.ogg"}, opened); err == nil || !strings.Contains(err.Error(), "at most") {
		t.Errorf("an oversized sound gave %v", err)
	}
}
