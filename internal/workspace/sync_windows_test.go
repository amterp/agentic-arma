package workspace_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/amterp/agentic-arma/internal/workspace"
	"golang.org/x/sys/windows"
)

func TestSyncPreservesAssetsWithWindowsFilenameAliases(t *testing.T) {
	store, source, scripts := fixture(t)
	const asset = "Long descriptive asset name.sqfdata"
	if err := os.WriteFile(filepath.Join(source, asset), []byte("asset"), 0600); err != nil {
		t.Fatal(err)
	}
	created, err := store.Create(t.Context(), "mission", source)
	if err != nil {
		t.Fatal(err)
	}
	assetPath := filepath.Join(filepath.Dir(created.MissionPath), asset)
	alternate := shortBaseName(t, assetPath)
	if strings.EqualFold(alternate, asset) || !strings.EqualFold(filepath.Ext(alternate), ".sqf") {
		t.Skip("the test volume does not generate the required short names")
	}
	if err := os.WriteFile(filepath.Join(scripts, alternate), []byte("script"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Sync(t.Context(), "mission", scripts, []string{alternate}, func(context.Context, workspace.Candidate) error { return nil }); err == nil {
		t.Fatal("sync accepted an input that resolves to an unrelated destination entry")
	}
	assertActive(t, store, created)
	if contents, err := os.ReadFile(assetPath); err != nil || string(contents) != "asset" {
		t.Fatalf("asset changed: %q, %v", contents, err)
	}
}

func shortBaseName(t *testing.T, name string) string {
	t.Helper()
	long, err := windows.UTF16PtrFromString(name)
	if err != nil {
		t.Fatal(err)
	}
	var short [4096]uint16
	n, err := windows.GetShortPathName(long, &short[0], uint32(len(short)))
	if err != nil || n == 0 || n >= uint32(len(short)) {
		t.Skipf("cannot determine the native short name: %v", err)
	}
	return filepath.Base(windows.UTF16ToString(short[:n]))
}
