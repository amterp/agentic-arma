package cli_test

import (
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/windows"
)

func TestPruneWindowsKeepsAnEntireHeldCopy(t *testing.T) {
	f := newPruneFixture(t)
	first := f.create()
	f.run(0, "sync", "lap", f.scripts)
	writeWorkspaceFile(t, f.scripts, "init.sqf", "third version")
	f.run(0, "sync", "lap", f.scripts)
	link := f.link(filepath.Join(f.root, "local", "aarma", "profile"), "old.VR", first.MissionPath)
	mission := filepath.Dir(first.MissionPath)
	closeFile := openHeldPruneFile(t, filepath.Join(mission, "audio", "clip.ogg"), windows.FILE_SHARE_READ)
	result := f.prune(0, "--apply")
	pruneOutcome(t, result, "test1", "held")
	pruneOutcome(t, result, "test2", "removed")
	assertWorkspaceFile(t, link, "mission.sqm", "original mission")
	assertWorkspaceFile(t, mission, "init.sqf", "initial script")
	assertWorkspaceFile(t, mission, "audio/clip.ogg", "asset")

	closeFile()
	pruneOutcome(t, f.prune(0, "--apply"), "test1", "removed")
	requireAbsent(t, filepath.Dir(mission))
	requireAbsent(t, link)
}

func TestPruneWindowsRenameGuard(t *testing.T) {
	dir := t.TempDir()
	writeWorkspaceFile(t, dir, "copy/nested/asset.txt", "asset")
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	closeFile := openHeldPruneFile(t, filepath.Join(dir, "copy", "nested", "asset.txt"),
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE)
	if err := root.Rename("copy", "isolated"); err == nil {
		t.Fatal("renamed a copy whose descendant was open with delete sharing")
	}
	assertWorkspaceFile(t, dir, "copy/nested/asset.txt", "asset")
	closeFile()
	if err := root.Rename("copy", "isolated"); err != nil {
		t.Fatalf("rename after closing the file: %v", err)
	}
}

func openHeldPruneFile(t *testing.T, path string, share uint32) func() {
	t.Helper()
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		t.Fatal(err)
	}
	file, err := windows.CreateFile(name, windows.GENERIC_READ, share, nil, windows.OPEN_EXISTING, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	closeFile := func() {
		if file != windows.InvalidHandle {
			if err := windows.CloseHandle(file); err != nil {
				t.Error(err)
			}
			file = windows.InvalidHandle
		}
	}
	t.Cleanup(closeFile)
	return closeFile
}
