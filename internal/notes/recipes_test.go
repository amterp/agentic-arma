package notes_test

import (
	"strings"
	"testing"
	"testing/fstest"

	"github.com/amterp/agentic-arma/internal/notes"
)

const validTest = "version: 1\nwall_limit_seconds: 60\nassertions:\n  - name: it ran\n    condition: |\n      ran\n    true_within_sim_seconds: 5\n"

func recipeFiles(change func(files map[string]string)) fstest.MapFS {
	files := map[string]string{
		"script-demo/recipe.json": `{"version":1,"id":"script-demo","does":"Does a thing.","needs":["nothing"],
			"silent_failures":["nothing"],"check":"Read the variable.","proof":{"status":"unproven","reason":"Not run yet."}}`,
		"script-demo/test.yaml":        validTest,
		"script-demo/mission/init.sqf": "ran = true;\n",
	}
	change(files)
	root := fstest.MapFS{}
	for name, text := range files {
		root[name] = &fstest.MapFile{Data: []byte(text)}
	}
	return root
}

func TestEmbeddedRecipesLoad(t *testing.T) {
	if _, _, err := notes.Library(); err != nil {
		t.Fatal(err)
	}
}

func TestRecipeIsRefusedWithTheReason(t *testing.T) {
	proven := func(digest string) string {
		return `{"version":1,"id":"script-demo","does":"Does a thing.","needs":["nothing"],"silent_failures":["nothing"],
			"check":"Read the variable.","proof":{"status":"proven","game_version":"2.22.154089","checked_on":"2026-11-28","files_sha256":"` + digest + `"}}`
	}
	loaded, err := notes.LoadRecipes(recipeFiles(func(map[string]string) {}))
	if err != nil {
		t.Fatal(err)
	}
	digest := loaded[0].FilesSHA256()
	for name, c := range map[string]struct {
		change func(files map[string]string)
		want   string
	}{
		"a proven recipe whose files match its digest": {func(f map[string]string) { f["script-demo/recipe.json"] = proven(digest) }, ""},
		"a proven recipe checked out with CRLF line endings": {func(f map[string]string) {
			f["script-demo/recipe.json"] = proven(digest)
			f["script-demo/mission/init.sqf"] = "ran = true;\r\n"
			f["script-demo/test.yaml"] = strings.ReplaceAll(validTest, "\n", "\r\n")
		}, ""},
		"a mission file edited after the proof": {func(f map[string]string) {
			f["script-demo/recipe.json"] = proven(digest)
			f["script-demo/mission/init.sqf"] = "ran = false;\n"
		}, "the files changed since the test passed"},
		"a test edited after the proof": {func(f map[string]string) {
			f["script-demo/recipe.json"] = proven(digest)
			f["script-demo/test.yaml"] = strings.Replace(validTest, "5", "6", 1)
		}, "the files changed since the test passed"},
		"a file added after the proof": {func(f map[string]string) {
			f["script-demo/recipe.json"] = proven(digest)
			f["script-demo/mission/description.ext"] = "author = \"x\";\n"
		}, "the files changed since the test passed"},
		"proven without a game version": {func(f map[string]string) {
			f["script-demo/recipe.json"] = strings.Replace(proven(digest), `"game_version":"2.22.154089",`, "", 1)
		}, "names the game version"},
		"unproven with a game version": {func(f map[string]string) {
			f["script-demo/recipe.json"] = strings.Replace(f["script-demo/recipe.json"], `"reason"`, `"game_version":"2.22.154089","reason"`, 1)
		}, "an unproven recipe gives a reason and no game version"},
		"an ID that is not the directory's": {func(f map[string]string) {
			f["script-demo/recipe.json"] = strings.Replace(f["script-demo/recipe.json"], `"id":"script-demo"`, `"id":"script-other"`, 1)
		}, "an ID matching the directory name"},
		"a test file aarma test would refuse":   {func(f map[string]string) { f["script-demo/test.yaml"] = "version: 2\n" }, "test.yaml:"},
		"a mission file sync would not install": {func(f map[string]string) { f["script-demo/mission/notes.txt"] = "x" }, "not one sync installs"},
		"no mission file":                       {func(f map[string]string) { delete(f, "script-demo/mission/init.sqf") }, "under mission/"},
		"a sound file added after the proof": {func(f map[string]string) {
			f["script-demo/recipe.json"] = proven(digest)
			f["script-demo/mission/sound/line.wav"] = "RIFF"
		}, "the files changed since the test passed"},
		"a sound file over the recipe limit": {func(f map[string]string) {
			f["script-demo/mission/sound/line.wav"] = strings.Repeat("x", 1<<20+1)
		}, "short tones"},
		"a stray file": {func(f map[string]string) { f["script-demo/verdict.json"] = "{}" }, `unexpected "verdict.json"`},
		"an unknown field": {func(f map[string]string) {
			f["script-demo/recipe.json"] = strings.Replace(f["script-demo/recipe.json"], `"version":1`, `"version":1,"extra":1`, 1)
		}, "unknown field"},
	} {
		_, err := notes.LoadRecipes(recipeFiles(c.change))
		switch {
		case c.want == "" && err != nil:
			t.Errorf("%s: %v", name, err)
		case c.want != "" && (err == nil || !strings.Contains(err.Error(), c.want)):
			t.Errorf("%s: got %v, want an error containing %q", name, err, c.want)
		}
	}
}

func TestSearchRecipesReadsTheFiles(t *testing.T) {
	loaded, err := notes.LoadRecipes(recipeFiles(func(f map[string]string) {
		f["script-demo/mission/init.sqf"] = "[] call BIS_fnc_example;\n"
	}))
	if err != nil {
		t.Fatal(err)
	}
	if found := notes.SearchRecipes(loaded, "bis_fnc_EXAMPLE"); len(found) != 1 {
		t.Fatalf("a function name in a mission file found %d recipes", len(found))
	}
	if found := notes.SearchRecipes(loaded, "no such text"); len(found) != 0 {
		t.Fatalf("unrelated text found %d recipes", len(found))
	}
}

func TestRecipeSoundFilesAreKeptByteForByte(t *testing.T) {
	wav := "RIFF\r\n\x00binary\r\n"
	recipes, err := notes.LoadRecipes(recipeFiles(func(f map[string]string) {
		f["script-demo/mission/sound/line.wav"] = wav
		f["script-demo/mission/dialogue/m01.bikb"] = "class Sentences {};\r\n"
	}))
	if err != nil {
		t.Fatal(err)
	}
	for _, file := range recipes[0].Mission {
		switch file.Path {
		case "sound/line.wav":
			if string(file.Data) != wav || file.Text != "" {
				t.Errorf("the sound was changed: %q", file.Data)
			}
		case "dialogue/m01.bikb":
			if file.Text != "class Sentences {};\n" || file.Data != nil {
				t.Errorf("the conversation file is not read as text: %+v", file)
			}
		}
	}
}
