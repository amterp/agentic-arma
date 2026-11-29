package cli_test

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/amterp/agentic-arma/internal/cli"
	snap "github.com/amterp/go-snap"
)

func TestPreferences(t *testing.T) {
	t.Setenv("RA_COLOR", "never")
	suite := snap.Suite{
		Inputs: []snap.Input{{Name: "FILE", Raw: true}, {Name: "SETUP"}},
		Actions: []snap.Action{
			{Name: "SHOW", Args: 0}, {Name: "ADD", Args: 0, HasBody: true}, {Name: "RUN", Args: -1},
		},
		Outputs: []snap.Output{
			{Name: "STDOUT", PerStep: true}, {Name: "STDERR", PerStep: true}, {Name: "EXIT", PerStep: true, Int: true},
			{Name: "FILE_AFTER", Raw: true},
		},
		Run: runPreferencesCase,
	}
	snap.Run(t, "testdata/preferences", &suite)
}

func runPreferencesCase(t *testing.T, c *snap.Case) {
	local := t.TempDir()
	dir := filepath.Join(local, "aarma")
	path := filepath.Join(dir, "preferences.md")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if c.Has("FILE") {
		if err := os.WriteFile(path, []byte(c.Text("FILE")), 0600); err != nil {
			t.Fatal(err)
		}
	}
	switch setup := c.Text("SETUP"); setup {
	case "":
	case "no aarma directory":
		if err := os.Remove(dir); err != nil {
			t.Fatal(err)
		}
	case "directory in its place":
		if err := os.Mkdir(path, 0700); err != nil {
			t.Fatal(err)
		}
	case "oversized":
		if err := os.WriteFile(path, bytes.Repeat([]byte("x"), 64<<10+1), 0600); err != nil {
			t.Fatal(err)
		}
	default:
		t.Fatalf("unknown SETUP %q", setup)
	}
	deps := cli.Dependencies{AppData: func() (string, error) { return local, nil }}
	clean := func(text string) string {
		for _, spelling := range []string{jsonPath(path), path} {
			text = strings.ReplaceAll(text, spelling, "<PREFERENCES>")
		}
		return text
	}
	for _, step := range c.Steps() {
		args := []string{"preferences"}
		switch step.Name {
		case "ADD":
			text := step.Body
			if text == "<64 KiB>" {
				text = strings.Repeat("x", 64<<10)
			}
			args = append(args, "add", text)
		case "RUN":
			args = step.Args
		}
		var stdout, stderr bytes.Buffer
		code := cli.Run(t.Context(), args, &stdout, &stderr, deps)
		step.Out("STDOUT", clean(stdout.String()))
		step.Out("STDERR", clean(stderr.String()))
		step.OutInt("EXIT", code)
	}
	after, err := os.ReadFile(path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		c.Out("FILE_AFTER", "<absent>")
	case err != nil:
		c.Out("FILE_AFTER", "<unreadable>")
	case len(after) > 1024:
		c.Out("FILE_AFTER", "<large>")
	default:
		c.Out("FILE_AFTER", string(after))
	}
}
