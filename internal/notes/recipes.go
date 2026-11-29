package notes

import (
	"bytes"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/amterp/agentic-arma/internal/scenario"
	"github.com/amterp/agentic-arma/internal/workspace"
)

//go:embed recipes
var authoredRecipes embed.FS

const (
	Proven   = "proven"
	Unproven = "unproven"
)

// Recipe is reviewed mission script for one job, kept as the files a
// mission would hold and the scenario test that proves them in the game.
type Recipe struct {
	Version        int      `json:"version"`
	ID             string   `json:"id"`
	Does           string   `json:"does"`
	Needs          []string `json:"needs"`
	SilentFailures []string `json:"silent_failures"`
	Check          string   `json:"check"`
	NotObserved    []string `json:"not_observed,omitempty"`
	LookUp         []string `json:"look_up,omitempty"`
	// EndsMission marks a recipe whose code ends the mission, which its
	// test proves by being cut short: see scripts/check-recipes.
	EndsMission bool  `json:"ends_mission,omitempty"`
	Proof       Proof `json:"proof"`
	// Mission holds the files under mission/, by path inside a mission
	// folder, and Test the scenario test, both as authored.
	Mission []MissionFile `json:"-"`
	Test    string        `json:"-"`
}

type MissionFile struct{ Path, Text string }

// Proof says whether the recipe's test has passed in the game. A proven
// recipe names the files that passed, so a later edit cannot stay proven.
type Proof struct {
	Status      string `json:"status"`
	GameVersion string `json:"game_version,omitempty"`
	CheckedOn   string `json:"checked_on,omitempty"`
	FilesSHA256 string `json:"files_sha256,omitempty"`
	Reason      string `json:"reason,omitempty"`
}

func Recipes() ([]Recipe, error) {
	root, err := fs.Sub(authoredRecipes, "recipes")
	if err != nil {
		return nil, err
	}
	return LoadRecipes(root)
}

// LoadRecipes reads one recipe from each directory of root.
func LoadRecipes(root fs.FS) ([]Recipe, error) {
	entries, err := fs.ReadDir(root, ".")
	if err != nil {
		return nil, err
	}
	var result []Recipe
	for _, entry := range entries {
		recipe, err := loadRecipe(root, entry)
		if err != nil {
			return nil, fmt.Errorf("invalid authored recipe %q: %w", entry.Name(), err)
		}
		result = append(result, recipe)
	}
	return result, nil
}

func loadRecipe(root fs.FS, entry fs.DirEntry) (Recipe, error) {
	if !entry.IsDir() {
		return Recipe{}, errors.New("a recipe is a directory")
	}
	dir := entry.Name()
	var recipe Recipe
	raw, err := fs.ReadFile(root, path.Join(dir, "recipe.json"))
	if err != nil {
		return Recipe{}, err
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&recipe); err != nil {
		return Recipe{}, err
	}
	if decoder.Decode(new(any)) != io.EOF {
		return Recipe{}, errors.New("unexpected data after recipe.json")
	}
	test, err := fs.ReadFile(root, path.Join(dir, "test.yaml"))
	if err != nil {
		return Recipe{}, err
	}
	recipe.Test = unixLines(test)
	top, err := fs.ReadDir(root, dir)
	if err != nil {
		return Recipe{}, err
	}
	for _, file := range top {
		if !slices.Contains([]string{"recipe.json", "test.yaml", "mission"}, file.Name()) {
			return Recipe{}, fmt.Errorf("unexpected %q: a recipe holds recipe.json, test.yaml and mission/", file.Name())
		}
	}
	mission := path.Join(dir, "mission")
	err = fs.WalkDir(root, mission, func(name string, entry fs.DirEntry, err error) error {
		if errors.Is(err, fs.ErrNotExist) && name == mission {
			return fs.SkipAll
		}
		if err != nil || entry.IsDir() {
			return err
		}
		text, err := fs.ReadFile(root, name)
		if err != nil {
			return err
		}
		recipe.Mission = append(recipe.Mission, MissionFile{strings.TrimPrefix(name, mission+"/"), unixLines(text)})
		return nil
	})
	if err != nil {
		return Recipe{}, err
	}
	return recipe, recipe.validate(dir)
}

// A checkout may turn line endings into CRLF. The digest and what a reader
// is shown must not depend on that.
func unixLines(text []byte) string {
	return strings.ReplaceAll(string(text), "\r\n", "\n")
}

func (r Recipe) validate(dir string) error {
	if r.Version != 1 || !noteID.MatchString(r.ID) || r.ID != dir {
		return errors.New("need format version 1 and an ID matching the directory name")
	}
	for name, text := range map[string]string{"does": r.Does, "check": r.Check} {
		if strings.TrimSpace(text) == "" {
			return fmt.Errorf("need %q", name)
		}
	}
	if len(r.Needs) == 0 || len(r.SilentFailures) == 0 {
		return errors.New("need what the code must be given and what fails silently; say \"nothing\" in one entry if so")
	}
	if len(r.Mission) == 0 {
		return errors.New("need one or more files under mission/")
	}
	for _, file := range r.Mission {
		if !workspace.AllowedScript(file.Path) || strings.TrimSpace(file.Text) == "" {
			return fmt.Errorf("mission file %q is empty or not one sync installs", file.Path)
		}
	}
	if _, problems := scenario.Parse([]byte(r.Test)); len(problems) > 0 {
		return fmt.Errorf("test.yaml: %s", problems[0])
	}
	proof := r.Proof
	switch proof.Status {
	case Unproven:
		if strings.TrimSpace(proof.Reason) == "" || proof.GameVersion != "" || proof.CheckedOn != "" || proof.FilesSHA256 != "" {
			return errors.New("an unproven recipe gives a reason and no game version, date or digest")
		}
	case Proven:
		if !gameVersion.MatchString(proof.GameVersion) || proof.Reason != "" {
			return errors.New("a proven recipe names the game version it passed in and gives no reason")
		}
		if _, err := time.Parse(time.DateOnly, proof.CheckedOn); err != nil {
			return fmt.Errorf("invalid checked date: %w", err)
		}
		if digest := r.FilesSHA256(); proof.FilesSHA256 != digest {
			return fmt.Errorf("the files changed since the test passed: proof names %q and they are %q. Run the test in the game again", proof.FilesSHA256, digest)
		}
	default:
		return fmt.Errorf("proof status is %q or %q", Proven, Unproven)
	}
	return nil
}

// FilesSHA256 is a digest of the mission files and the test.
func (r Recipe) FilesSHA256() string {
	files := append([]MissionFile{{"test.yaml", r.Test}}, r.Mission...)
	for i := range r.Mission {
		files[i+1].Path = "mission/" + files[i+1].Path
	}
	slices.SortFunc(files, func(a, b MissionFile) int { return strings.Compare(a.Path, b.Path) })
	hash := sha256.New()
	for _, file := range files {
		fmt.Fprintf(hash, "%s\x00%d\x00%s", file.Path, len(file.Text), file.Text)
	}
	return hex.EncodeToString(hash.Sum(nil))
}

// SearchRecipes matches the query against a recipe's ID, its prose and its
// files, so a function name finds the recipe that calls it.
func SearchRecipes(all []Recipe, query string) []Recipe {
	query = strings.ToLower(query)
	matches := []Recipe{}
	for _, recipe := range all {
		text := []string{recipe.ID, recipe.Does, recipe.Check}
		text = append(append(text, recipe.Needs...), recipe.SilentFailures...)
		for _, file := range recipe.Mission {
			text = append(text, file.Text)
		}
		if strings.Contains(strings.ToLower(strings.Join(text, "\n")), query) {
			matches = append(matches, recipe)
		}
	}
	return matches
}

// Library returns every note and recipe, whose IDs share one namespace.
func Library() ([]Note, []Recipe, error) {
	all, err := All()
	if err != nil {
		return nil, nil, err
	}
	recipes, err := Recipes()
	if err != nil {
		return nil, nil, err
	}
	for _, recipe := range recipes {
		if slices.ContainsFunc(all, func(note Note) bool { return note.ID == recipe.ID }) {
			return nil, nil, fmt.Errorf("note and recipe share the ID %q", recipe.ID)
		}
	}
	return all, recipes, nil
}
