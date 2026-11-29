package check

import (
	"os"
	"path/filepath"
	"testing"
)

func TestConformanceMissionStructure(t *testing.T) {
	path := filepath.Join("..", "..", "fixtures", "missions", "conformance.VR", "mission.sqm")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	mission, problem := parseConfig(data)
	if problem != nil {
		t.Fatalf("%s:%d: %s", path, problem.line, problem.message)
	}
	if findings := checkEntityIDs(mission, false); len(findings) != 0 {
		t.Fatalf("%s: invalid entity IDs: %+v", path, findings)
	}
}
