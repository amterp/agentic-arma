package cli_test

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/amterp/agentic-arma/internal/check"
	"github.com/amterp/agentic-arma/internal/cli"
	snap "github.com/amterp/go-snap"
)

func TestCheck(t *testing.T) {
	t.Setenv("RA_COLOR", "never")
	suite := snap.Suite{
		Inputs:  []snap.Input{{Name: "ARGS", List: true}, {Name: "HEMTT"}},
		Outputs: []snap.Output{{Name: "STDOUT"}, {Name: "STDERR"}, {Name: "EXIT", Int: true}},
		Run:     runCheckCase,
	}
	snap.Run(t, "testdata/check", &suite)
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
			if err := os.WriteFile(filepath.Join(dir, args[4]), []byte(`class Mission { init="hint _unbound;"; };`), 0o600); err != nil {
				t.Fatal(err)
			}
			return check.ProcessResult{}, nil
		case "check":
			return fakeCheck(t, dir, kind), nil
		default:
			t.Fatalf("unexpected HEMTT arguments %v", args)
			return check.ProcessResult{}, nil
		}
	})
	var stdout, stderr bytes.Buffer
	code := cli.Run(t.Context(), args, &stdout, &stderr, cli.Dependencies{HEMTT: runner})
	c.Out("STDOUT", stdout.String())
	c.Out("STDERR", stderr.String())
	c.OutInt("EXIT", code)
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
	if kind == "directive" {
		return check.ProcessResult{Stdout: "INFO Compiled 0 sqf files\n"}
	}
	if kind == "binary" {
		return check.ProcessResult{Stdout: "INFO Compiled 1 sqf files\n", Stderr: `help[L-S13]: Undefined variable
  ┌─ addons/mission/source/aarma-field-00001.sqf:1:6
`}
	}
	source := filepath.Join(dir, "addons", "mission", "source")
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
		if string(data) != "private _caption = \"Ready\";\nhint _caption;\n" {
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
