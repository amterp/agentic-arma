package cli_test

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/amterp/agentic-arma/internal/bridge/client"
	"github.com/amterp/agentic-arma/internal/bridge/transport"
	"github.com/amterp/agentic-arma/internal/check"
	"github.com/amterp/agentic-arma/internal/cli"
	"github.com/amterp/agentic-arma/internal/game"
	"github.com/amterp/agentic-arma/internal/gamedata"
	"github.com/amterp/agentic-arma/internal/gameproc"
	snap "github.com/amterp/go-snap"
)

func TestCheck(t *testing.T) {
	t.Setenv("RA_COLOR", "never")
	suite := snap.Suite{
		Inputs:  []snap.Input{{Name: "ARGS", List: true}, {Name: "HEMTT"}, {Name: "CLASSES"}},
		Outputs: []snap.Output{{Name: "STDOUT"}, {Name: "STDERR"}, {Name: "EXIT", Int: true}},
		Run:     runCheckCase,
	}
	snap.Run(t, "testdata/check", &suite)
}

func TestEmbeddedPreprocessing(t *testing.T) {
	for _, tc := range []struct {
		name    string
		script  string
		problem string
		binary  bool
	}{
		{"line comment", `hint "Ready"; // a note`, "a line comment", false},
		{"block comment", `hint /* a note */ "Ready";`, "a block comment", false},
		{"indented directive on the next line", "hint 'Ready';\n  #define CAPTION 'Done'\nhint CAPTION;", "a preprocessor directive", false},
		{"built-in macro", `hint str __LINE__;`, "the preprocessor macro __LINE__", false},
		{"built-in macro in single quotes", `hint '__LINE__';`, "the preprocessor macro __LINE__", false},
		{"converted field", `hint "Ready"; // a note`, "a line comment", true},
		{"quoted markers and hash select", `hint "Read ""http://example.invalid/*tag*/#frag"" __LINE__"; hint 'It''s http://example.invalid/*tag*/#frag'; hint (["Ready"] # 0);`, "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mission := t.TempDir()
			text := `class Mission { init = "` + strings.ReplaceAll(tc.script, `"`, `""`) + `"; };`
			data := text
			if tc.binary {
				data = "\x00raPfixture"
			}
			if err := os.WriteFile(filepath.Join(mission, "mission.sqm"), []byte(data), 0o600); err != nil {
				t.Fatal(err)
			}
			runner := runnerFunc(func(_ context.Context, dir string, args ...string) (check.ProcessResult, error) {
				switch args[0] {
				case "--version":
					return check.ProcessResult{Stdout: "hemtt fixture-version\n"}, nil
				case "utils":
					return check.ProcessResult{}, os.WriteFile(filepath.Join(dir, args[4]), []byte(text), 0o600)
				case "check":
					return check.ProcessResult{Stdout: "INFO Compiled 1 sqf files\n"}, nil
				default:
					t.Fatalf("unexpected HEMTT arguments %v", args)
					return check.ProcessResult{}, nil
				}
			})
			var stdout, stderr bytes.Buffer
			status := cli.Run(t.Context(), []string{"check", "--all-lints", mission}, &stdout, &stderr, checkDeps(t, runner, true))
			wantStatus, wantStderr := 0, ""
			if tc.problem != "" {
				location := "mission.sqm:1"
				if tc.binary {
					location = "mission.sqm"
				}
				wantStatus = 3
				message := fmt.Sprintf(`%s field "Mission.init" contains %s. HEMTT preprocesses field text before linting`, location, tc.problem)
				wantStderr = fmt.Sprintf("aarma check: %q\n", message)
			}
			if status != wantStatus || stderr.String() != wantStderr {
				t.Fatalf("exit %d, want %d\nstderr: %q\nwant:   %q\n%s", status, wantStatus, stderr.String(), wantStderr, stdout.String())
			}
		})
	}
}

func runCheckCase(t *testing.T, c *snap.Case) {
	args := c.List("ARGS")
	kind := c.Text("HEMTT")
	if kind == "binary" {
		mission := t.TempDir()
		if err := os.WriteFile(filepath.Join(mission, "mission.sqm"), []byte("\x00raPfixture"), 0o600); err != nil {
			t.Fatal(err)
		}
		args = append(args, mission)
	}
	runner := runnerFunc(func(_ context.Context, dir string, args ...string) (check.ProcessResult, error) {
		if kind == "missing" {
			return check.ProcessResult{}, check.ErrMissingHEMTT
		}
		switch args[0] {
		case "--version":
			if kind == "unused" {
				t.Fatal("default check started HEMTT with no admitted rules")
			}
			return check.ProcessResult{Stdout: "hemtt fixture-version\n"}, nil
		case "utils":
			if kind != "binary" {
				t.Fatal("text input sent to derapify")
			}
			text := `class EditorData { class ItemIDProvider { nextID=1; }; };
class Mission { init="hint _unbound;"; class Entities { class Item0 { id=1; }; }; };`
			if err := os.WriteFile(filepath.Join(dir, args[4]), []byte(text), 0o600); err != nil {
				t.Fatal(err)
			}
			return check.ProcessResult{}, nil
		case "check":
			if kind == "structure malformed" || kind == "directive" {
				t.Fatal("HEMTT check ran after mission.sqm parsing failed")
			}
			return fakeCheck(t, dir, kind), nil
		default:
			t.Fatalf("unexpected HEMTT arguments %v", args)
			return check.ProcessResult{}, nil
		}
	})
	var stdout, stderr bytes.Buffer
	code := cli.Run(t.Context(), args, &stdout, &stderr, checkDeps(t, runner, c.Text("CLASSES") != "none"))
	c.Out("STDOUT", stdout.String())
	c.Out("STDERR", stderr.String())
	c.OutInt("EXIT", code)
}

// checkDeps gives `check` a cache and no running game. With a dump, the
// cache holds a classes dump of an invented modset, so the cases about other
// rules run with full coverage.
func checkDeps(t *testing.T, runner check.Runner, dump bool) cli.Dependencies {
	t.Helper()
	cache := t.TempDir()
	if dump {
		store, err := gamedata.Open(filepath.Join(cache, "aarma"))
		if err != nil {
			t.Fatal(err)
		}
		source := gamedata.NewSource(gamedata.Identity{VersionNumber: 222, Build: 1, Language: "English"}, time.Date(2026, 5, 6, 7, 8, 9, 0, time.UTC))
		if _, _, err := store.SaveClasses(gamedata.NewClasses(source, []gamedata.Class{}, []string{})); err != nil {
			t.Fatal(err)
		}
	}
	noGame := client.NewLocal()
	noGame.Dial = func(context.Context, uint32) (transport.Conn, uint32, error) { return nil, 0, gameproc.ErrNoGame }
	return cli.Dependencies{
		HEMTT:    runner,
		CacheDir: func() (string, error) { return cache, nil },
		Bridge:   noGame,
		Clock:    game.Clock{Now: time.Now, Sleep: func(context.Context, time.Duration) error { return nil }},
	}
}

type runnerFunc func(context.Context, string, ...string) (check.ProcessResult, error)

func (r runnerFunc) Run(ctx context.Context, dir string, args ...string) (check.ProcessResult, error) {
	return r(ctx, dir, args...)
}

func fakeCheck(t *testing.T, dir, kind string) check.ProcessResult {
	t.Helper()
	if kind == "crash" {
		return check.ProcessResult{ExitCode: 1, Stderr: "HEMTT crashed"}
	}
	if kind == "invalid text" {
		return check.ProcessResult{
			Stdout: "INFO Compiled 5 sqf files\n",
			Stderr: "warning[L-S12]: " + strings.Repeat("\x80", 1100) +
				"\n  ┌─ addons/mission/source/init.sqf:2:1\n",
		}
	}
	if kind == "binary" {
		return check.ProcessResult{Stdout: "INFO Compiled 1 sqf files\n", Stderr: `help[L-S13]: Undefined variable
  ┌─ addons/mission/source/aarma-field-00001.sqf:1:6
`}
	}
	source := filepath.Join(dir, "addons", "mission", "source")
	if strings.HasPrefix(kind, "structure") {
		if _, err := os.Stat(filepath.Join(source, "scripts", "Caption.sqf")); err == nil {
			return check.ProcessResult{Stdout: "INFO Compiled 1 sqf files\n"}
		}
		return check.ProcessResult{Stdout: "INFO Compiled 0 sqf files\n"}
	}
	if kind == "nested" {
		for _, staged := range []string{"bad.sqf", "child/bad.sqf"} {
			if _, err := os.Stat(filepath.Join(source, filepath.FromSlash(staged))); err == nil {
				return check.ProcessResult{
					Stdout: "INFO Compiled 1 sqf files\n",
					Stderr: "help[L-S13]: Undefined variable\n  ┌─ addons/mission/source/" + staged + ":1:6\n",
				}
			}
		}
		return check.ProcessResult{Stdout: "INFO Compiled 0 sqf files\n"}
	}
	if _, err := os.Stat(filepath.Join(source, "include", "message.hpp")); err == nil {
		data, err := os.ReadFile(filepath.Join(source, "aarma-field-00001.sqf"))
		if err != nil {
			t.Fatal(err)
		}
		if string(data) != "private __caption__ = \"Ready\";\nhint __caption__;\nhint 'a // b /* literal */';\n" {
			t.Fatalf("embedded init as seen by HEMTT was %q", data)
		}
		return check.ProcessResult{Stdout: "INFO Compiled 5 sqf files\n"}
	}
	return check.ProcessResult{Stdout: "INFO Compiled 10 sqf files\n", ExitCode: 1, Stderr: `warning[L-S12]: Invalid argument type
  ┌─ addons\mission\source\type.sqf:1:1
error[SPE2]: SQF syntax could not be parsed
  ┌─ addons/mission/source/aarma-field-00002.sqf:1:14
`}
}

func TestRealHEMTT(t *testing.T) {
	if os.Getenv("AARMA_REAL_HEMTT") != "1" {
		t.Skip("set AARMA_REAL_HEMTT=1 to run user-installed HEMTT")
	}
	if _, err := exec.LookPath("hemtt"); err != nil {
		t.Skip("HEMTT is unavailable on PATH")
	}
	deps := cli.Dependencies{HEMTT: check.HEMTT{}}
	for _, test := range []struct {
		name string
		code int
		want []string
	}{
		{"clean", 0, []string{"Lint findings: 0. Blocking diagnostics: 0", "SQF files staged: 1. Embedded fields staged: 4"}},
		{"defects", 3, []string{"L-S12", "L-S08", "L-S02UE", "L-S13", "SPE2", "Attributes.init", "Attributes.condition"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			code := cli.Run(t.Context(), []string{"check", "--all-lints", filepath.Join("testdata", "missions", test.name)}, &stdout, &stderr, deps)
			if code != test.code || stderr.Len() != 0 {
				t.Fatalf("exit %d, wanted %d\n%s\n%s", code, test.code, stdout.String(), stderr.String())
			}
			for _, fragment := range test.want {
				if !strings.Contains(stdout.String(), fragment) {
					t.Errorf("output missing %q\n%s", fragment, stdout.String())
				}
			}
		})
	}
}
