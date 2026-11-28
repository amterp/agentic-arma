package workspace

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSyncRejectsASaveMadeAfterStaging(t *testing.T) {
	root := t.TempDir()
	source := filepath.Join(root, "Mission.VR")
	if err := os.Mkdir(source, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(source, missionFile), []byte("before save"), 0600); err != nil {
		t.Fatal(err)
	}
	store := Store{RootDir: filepath.Join(root, "workspaces")}
	original, err := store.Create(t.Context(), "lap", source)
	if err != nil {
		t.Fatal(err)
	}
	w, err := store.lock("lap")
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	mission, stage, _ := w.syncPaths()
	old, err := checkedDir(w.root, mission)
	if err != nil {
		t.Fatal(err)
	}
	_, err = copyTo(t.Context(), old, w.root, stage)
	old.Close()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(original.MissionPath, []byte("saved in Eden"), 0600); err != nil {
		t.Fatal(err)
	}
	err = w.publishSync(t.Context(), original.RevisionSHA256)
	if err == nil || !strings.Contains(err.Error(), "active mission changed") {
		t.Fatalf("published over a save made after staging: %v", err)
	}
	body, err := os.ReadFile(original.MissionPath)
	if err != nil || string(body) != "saved in Eden" {
		t.Fatalf("did not restore the mission with its save: %q, %v", body, err)
	}
}

func TestInterruptedSyncRetainsThePreviousFolderAfterPublish(t *testing.T) {
	dir := t.TempDir()
	source := filepath.Join(dir, "Mission.VR")
	if err := os.Mkdir(source, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(source, missionFile), []byte("original"), 0600); err != nil {
		t.Fatal(err)
	}
	store := Store{RootDir: filepath.Join(dir, "workspaces")}
	original, err := store.Create(t.Context(), "lap", source)
	if err != nil {
		t.Fatal(err)
	}
	workspaceDir := filepath.Join(store.RootDir, "ws-lap")
	activeDir := filepath.Dir(original.MissionPath)
	if err := os.Rename(activeDir, filepath.Join(workspaceDir, ".sync-old")); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(activeDir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(original.MissionPath, []byte("published"), 0600); err != nil {
		t.Fatal(err)
	}
	active, err := store.Active(t.Context(), "lap")
	if err != nil {
		t.Fatal(err)
	}
	defer active.Close()
	if active.MissionPath != original.MissionPath || active.RevisionSHA256 == original.RevisionSHA256 {
		t.Fatalf("published revision was lost: %+v", active.Mission)
	}
	recovered, err := filepath.Glob(filepath.Join(workspaceDir, ".sync-recovered-*", missionFile))
	if err != nil || len(recovered) != 1 {
		t.Fatalf("previous mission should be kept once: %v, %v", recovered, err)
	}
	body, err := os.ReadFile(recovered[0])
	if err != nil || string(body) != "original" {
		t.Fatalf("previous mission contents: %q, %v", body, err)
	}
}
