package workspace_test

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/amterp/agentic-arma/internal/workspace"
)

func TestEveryCopyOfEveryWorkspaceIsListedWithTheSelectedOneMarked(t *testing.T) {
	store, source, scripts := fixture(t)
	first, err := store.Create(t.Context(), "mission", source)
	if err != nil {
		t.Fatal(err)
	}
	second, err := store.Sync(t.Context(), "mission", scripts, nil, opened)
	if err != nil {
		t.Fatal(err)
	}
	other, err := store.Create(t.Context(), "other", source)
	if err != nil {
		t.Fatal(err)
	}
	copies, busy, err := store.Copies(t.Context())
	if err != nil || len(busy) != 0 {
		t.Fatalf("copies: %v, busy %v", err, busy)
	}
	got := map[string]string{}
	for _, c := range copies {
		got[c.MissionDir] = fmt.Sprintf("%s selected=%t", c.Workspace, c.Selected)
	}
	want := map[string]string{
		filepath.Dir(first.MissionPath):  "mission selected=false",
		filepath.Dir(second.MissionPath): "mission selected=true",
		filepath.Dir(other.MissionPath):  "other selected=true",
	}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("copies %v, want %v", got, want)
	}

	held, err := store.Active(t.Context(), "other")
	if err != nil {
		t.Fatal(err)
	}
	defer held.Close()
	copies, busy, err = store.Copies(t.Context())
	if err != nil || len(copies) != 2 || fmt.Sprint(busy) != "[other]" {
		t.Fatalf("with a workspace held: %d copies, busy %v, %v", len(copies), busy, err)
	}
}

func TestACopyIsComparedWithAMomentInThePast(t *testing.T) {
	store, source, _ := fixture(t)
	created, err := store.Create(t.Context(), "mission", source)
	if err != nil {
		t.Fatal(err)
	}
	copies, _, _ := store.Copies(t.Context())
	id, dir := copies[0].ID, filepath.Dir(created.MissionPath)
	start := time.Now()
	setTimes := func(at time.Time) {
		t.Helper()
		err := filepath.WalkDir(dir, func(path string, _ os.DirEntry, err error) error {
			if err != nil {
				return err
			}
			return os.Chtimes(path, at, at)
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	inspect := func(digest bool) workspace.CopyFiles {
		t.Helper()
		files, err := store.InspectCopy(t.Context(), "mission", id, start, digest)
		if err != nil {
			t.Fatal(err)
		}
		return files
	}

	setTimes(start.Add(-time.Hour))
	if got := inspect(true); got.ChangedSince || got.Gone || got.SHA256 != created.RevisionSHA256 {
		t.Fatalf("untouched copy: %+v, created as %s", got, created.RevisionSHA256)
	}
	if got := inspect(false); got.SHA256 != "" {
		t.Fatalf("a digest nobody asked for: %+v", got)
	}

	if err := os.Chtimes(filepath.Join(dir, "init.sqf"), start.Add(time.Minute), start.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	if got := inspect(false); !got.ChangedSince {
		t.Fatal("a file modified after the moment was not noticed")
	}

	setTimes(start.Add(-time.Hour))
	if err := os.Remove(filepath.Join(dir, "init.sqf")); err != nil {
		t.Fatal(err)
	}
	if got := inspect(false); !got.ChangedSince {
		t.Fatal("a file removed after the moment was not noticed")
	}

	for _, missing := range [][2]string{{"mission", "nosuchcopy"}, {"nosuchworkspace", id}} {
		got, err := store.InspectCopy(t.Context(), missing[0], missing[1], start, true)
		if err != nil || !got.Gone {
			t.Fatalf("%v: %+v, %v", missing, got, err)
		}
	}
}
