package winfs_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/amterp/agentic-arma/internal/winfs"
)

func TestLinkReachesTheTargetAndUnlinkLeavesItAlone(t *testing.T) {
	dir := t.TempDir()
	target, link := filepath.Join(dir, "target"), filepath.Join(dir, "link.VR")
	if err := os.Mkdir(target, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(target, "mission.sqm"), []byte("mission"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := winfs.Link(link, target); err != nil {
		t.Fatal(err)
	}
	through, err := os.Stat(filepath.Join(link, "mission.sqm"))
	direct, statErr := os.Stat(filepath.Join(target, "mission.sqm"))
	if err != nil || statErr != nil || !os.SameFile(through, direct) {
		t.Fatalf("the link does not reach the target's file: %v, %v", err, statErr)
	}
	if err := winfs.Link(link, target); err == nil {
		t.Fatal("made a link over an existing one")
	}
	if err := winfs.Unlink(target); err == nil {
		t.Fatal("removed an ordinary directory")
	}
	if err := winfs.Unlink(link); err != nil {
		t.Fatal(err)
	}
	if body, err := os.ReadFile(filepath.Join(target, "mission.sqm")); err != nil || string(body) != "mission" {
		t.Fatalf("the target was touched: %q, %v", body, err)
	}
	if locked, err := winfs.WriteLocked(filepath.Join(target, "mission.sqm")); err != nil || locked {
		t.Fatalf("a file nobody holds reads as locked: %v, %v", locked, err)
	}
}
