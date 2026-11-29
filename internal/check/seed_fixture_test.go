package check

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/amterp/agentic-arma/internal/mission"
)

// The game has loaded, previewed and saved the fixture mission. A generated
// mission is trusted only as far as it has the fixture's shape: the same
// classes and keys, with the same values where a value says what the entity
// is, and only the first of the fixture's four units.
func TestSeedHasTheFixtureShape(t *testing.T) {
	fixturePath := filepath.Join("..", "..", "fixtures", "missions", "conformance.VR", "mission.sqm")
	data, err := os.ReadFile(fixturePath)
	if err != nil {
		t.Fatal(err)
	}
	fixture, problem := parseConfig(data)
	if problem != nil {
		t.Fatalf("%s:%d: %s", fixturePath, problem.line, problem.message)
	}
	seedText, err := mission.Seed("conformance", "VR", mission.DefaultPlayerASL)
	if err != nil {
		t.Fatal(err)
	}
	seed, problem := parseConfig(seedText)
	if problem != nil {
		t.Fatalf("generated mission.sqm:%d: %s", problem.line, problem.message)
	}
	if findings := checkEntityIDs(seed, false); len(findings) != 0 {
		t.Fatalf("generated mission has invalid entity IDs: %+v", findings)
	}

	want := flatten(fixture, "")
	for key := range want {
		// The fixture's three other units, and the counts and ID they change.
		if strings.HasPrefix(key, "Mission/Entities/Item1/") || strings.HasPrefix(key, "Mission/Entities/Item2/") ||
			strings.HasPrefix(key, "Mission/Entities/Item3/") {
			delete(want, key)
		}
	}
	want["Mission/Entities/items"] = "1"
	want["EditorData/ItemIDProvider/nextID"] = "2"
	got := flatten(seed, "")
	for _, key := range sortedKeys(want) {
		if got[key] != want[key] {
			t.Errorf("%s: generated %q, fixture %q", key, got[key], want[key])
		}
	}
	for _, key := range sortedKeys(got) {
		if _, ok := want[key]; !ok {
			t.Errorf("%s: generated mission has a key the fixture lacks", key)
		}
	}
}

var spaces = regexp.MustCompile(`\s+`)

// flatten maps each value's class path to its text, with whitespace removed.
func flatten(body *config, prefix string) map[string]string {
	result := make(map[string]string)
	for _, entry := range body.entries {
		key := prefix + entry.name.value
		if entry.class != nil {
			result[key+"/"] = "class"
			for k, v := range flatten(entry.class, key+"/") {
				result[k] = v
			}
			continue
		}
		result[key] = spaces.ReplaceAllString(entry.value.text, "")
	}
	return result
}

func sortedKeys(values map[string]string) []string {
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	slices.Sort(keys)
	return keys
}
