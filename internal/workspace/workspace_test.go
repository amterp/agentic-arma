package workspace_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"

	"github.com/amterp/agentic-arma/internal/workspace"
)

func TestRestoreActivatesOnlyConfirmedCheckpoint(t *testing.T) {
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
	edited, err := store.Sync(t.Context(), "mission", scripts, nil)
	if err != nil {
		t.Fatal(err)
	}
	unconfirmed, err := store.Restore(t.Context(), "mission", "save", func(context.Context, workspace.Mission) (string, error) {
		return "", errors.New("no confirmation")
	})
	if err == nil {
		t.Fatal("unexpected activation without confirmation")
	}
	if _, err := os.Stat(unconfirmed.MissionPath); err != nil {
		t.Fatalf("unconfirmed copy could be in use: %v", err)
	}
	assertActive(t, store, edited)

	restored, err := store.Restore(t.Context(), "mission", "save", func(_ context.Context, candidate workspace.Mission) (string, error) {
		if candidate.RevisionSHA256 != saved.RevisionSHA256 || candidate.MissionPath == saved.MissionPath {
			return "", fmt.Errorf("wrong candidate: %+v", candidate)
		}
		reported := filepath.Dir(candidate.MissionPath)
		if runtime.GOOS == "windows" {
			reported = strings.ToLower(reported)
		}
		return reported, nil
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
	_, err = store.Restore(t.Context(), "mission", "save", func(context.Context, workspace.Mission) (string, error) {
		t.Fatal("opened a tampered checkpoint")
		return "", nil
	})
	if err == nil {
		t.Fatal("tampered checkpoint accepted")
	}
	assertActive(t, store, restored)
}

func TestInterruptedSyncRecoversThePreviousPath(t *testing.T) {
	store, source, _ := fixture(t)
	original, err := store.Create(t.Context(), "mission", source)
	if err != nil {
		t.Fatal(err)
	}
	parent := filepath.Join(store.RootDir, "ws-mission")
	stage := filepath.Join(parent, ".sync-new")
	if err := os.Mkdir(stage, 0700); err != nil {
		t.Fatal(err)
	}
	previous := filepath.Join(parent, ".sync-old")
	if err := os.Rename(filepath.Dir(original.MissionPath), previous); err != nil {
		t.Fatal(err)
	}
	assertActive(t, store, original)
	for _, scratch := range []string{stage, previous} {
		if _, err := os.Stat(scratch); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("transaction directory remains: %q: %v", scratch, err)
		}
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
