package workspace

import (
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/windows"
)

func TestPruneWindowsReportsBytesRemovedBeforeFailure(t *testing.T) {
	dir := t.TempDir()
	folder := filepath.Join(dir, "mission.VR")
	if err := os.Mkdir(folder, 0700); err != nil {
		t.Fatal(err)
	}
	removed := filepath.Join(folder, "a.txt")
	held := filepath.Join(folder, "z.txt")
	for _, path := range []string{removed, held} {
		if err := os.WriteFile(path, []byte("asset"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	name, err := windows.UTF16PtrFromString(held)
	if err != nil {
		t.Fatal(err)
	}
	file, err := windows.CreateFile(name, windows.GENERIC_READ, windows.FILE_SHARE_READ, nil, windows.OPEN_EXISTING, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer windows.CloseHandle(file)
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	sizeBytes, err := removePrunedContents(t.Context(), root, "mission.VR")
	if err == nil || sizeBytes != int64(len("asset")) {
		t.Fatalf("removed %d bytes, err %v", sizeBytes, err)
	}
	if _, err := os.Stat(removed); !os.IsNotExist(err) {
		t.Fatalf("first file still present: %v", err)
	}
	if got, err := os.ReadFile(held); err != nil || string(got) != "asset" {
		t.Fatalf("held file changed: %q, %v", got, err)
	}
}
