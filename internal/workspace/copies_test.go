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
	all, err := store.Inventory(t.Context())
	if err != nil || len(all.Busy) != 0 || fmt.Sprint(all.Workspaces) != "[mission other]" {
		t.Fatalf("inventory: %v, %+v", err, all)
	}
	got := map[string]string{}
	for _, c := range all.Copies {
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
	all, err = store.Inventory(t.Context())
	if err != nil || len(all.Copies) != 2 || fmt.Sprint(all.Busy) != "[other]" || len(all.Workspaces) != 2 {
		t.Fatalf("with a workspace held: %+v, %v", all, err)
	}
}

func TestACopyIsComparedWithAMomentInThePast(t *testing.T) {
	store, source, _ := fixture(t)
	created, err := store.Create(t.Context(), "mission", source)
	if err != nil {
		t.Fatal(err)
	}
	all, _ := store.Inventory(t.Context())
	id, dir := all.Copies[0].ID, filepath.Dir(created.MissionPath)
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
