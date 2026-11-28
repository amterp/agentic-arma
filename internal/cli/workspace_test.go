package cli_test

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/amterp/agentic-arma/internal/cli"
	"github.com/amterp/agentic-arma/internal/workspace"
)

func TestWorkspaceBatchAndCheckpoint(t *testing.T) {
	root := t.TempDir()
	workspaces := filepath.Join(root, "workspaces")
	source := filepath.Join(root, "fixture.VR")
	scripts := filepath.Join(root, "edited")
	writeWorkspaceFile(t, source, "mission.sqm", "editor data")
	writeWorkspaceFile(t, source, "init.sqf", "old script")
	writeWorkspaceFile(t, source, "audio/intro.ogg", "mission asset")
	writeWorkspaceFile(t, scripts, "init.sqf", "new script")
	writeWorkspaceFile(t, scripts, "nested/extra.SQF", "second script")
	writeWorkspaceFile(t, scripts, "mission.sqm", "not the active mission")

	run := func(wantCode int, args ...string) string {
		t.Helper()
		var stdout, stderr bytes.Buffer
		args = append(args, "--workspace-root", workspaces)
		code := cli.Run(t.Context(), args, &stdout, &stderr, cli.Dependencies{NewID: func() string { return "copy1" }})
		if code != wantCode {
			t.Fatalf("%v exited %d, want %d. stdout=%s stderr=%s", args, code, wantCode, &stdout, &stderr)
		}
		if code != 0 {
			return stderr.String()
		}
		return stdout.String()
	}
	if got := strings.TrimSpace(run(0, "workspace", "list")); got != "[]" {
		t.Fatalf("empty workspace list: %s", got)
	}
	created := workspaceJSON[workspace.Mission](t, run(0, "workspace", "create", "lap", source))
	commands := workspaceJSON[[]workspace.Mission](t, run(0, "workspace", "list"))
	if len(commands) != 1 || commands[0] != created {
		t.Fatalf("workspace list: %+v", commands)
	}
	active := filepath.Dir(created.MissionPath)
	assertWorkspaceFile(t, active, "audio/intro.ogg", "mission asset")

	saved := workspaceJSON[workspace.Checkpoint](t, run(0, "checkpoint", "create", "lap", "before"))
	if saved.Source != "disk" || saved.RevisionSHA256 != created.RevisionSHA256 {
		t.Fatalf("checkpoint: %+v, workspace: %+v", saved, created)
	}
	checkpoints := workspaceJSON[[]workspace.Checkpoint](t, run(0, "checkpoint", "list", "lap"))
	if len(checkpoints) != 1 || checkpoints[0] != saved {
		t.Fatalf("checkpoint list: %+v", checkpoints)
	}
	run(3, "checkpoint", "create", "lap", "before")
	run(3, "workspace", "create", "lap", source)
	run(3, "sync", "lap", scripts, "init.sqf", "missing.sqf")
	run(3, "sync", "lap", scripts, "../escape.sqf")
	run(3, "sync", "lap", scripts, "AUX.sqf")
	run(3, "sync", "lap", scripts, "mission.sqm")
	assertWorkspaceFile(t, active, "init.sqf", "old script")

	changed := workspaceJSON[workspace.Mission](t, run(0, "sync", "lap", scripts, "init.sqf", "nested/extra.SQF"))
	if changed.MissionPath != created.MissionPath || changed.RevisionSHA256 == created.RevisionSHA256 {
		t.Fatalf("sync, before=%+v, after=%+v", created, changed)
	}
	assertWorkspaceFile(t, active, "init.sqf", "new script")
	assertWorkspaceFile(t, active, "nested/extra.SQF", "second script")
	assertWorkspaceFile(t, active, "mission.sqm", "editor data")
	assertWorkspaceFile(t, source, "init.sqf", "old script")
	assertWorkspaceFile(t, filepath.Dir(saved.MissionPath), "init.sqf", "old script")
	repeated := workspaceJSON[workspace.Mission](t, run(0, "sync", "lap", scripts))
	if repeated != changed {
		t.Fatalf("sync repeated: got %+v, want %+v", repeated, changed)
	}

	writeWorkspaceFile(t, scripts, "nested/additional.hpp", "included content")
	all := workspaceJSON[workspace.Mission](t, run(0, "sync", "lap", scripts))
	if all.RevisionSHA256 == repeated.RevisionSHA256 {
		t.Fatalf("directory sync: expected a new revision, got %+v", all)
	}
	assertWorkspaceFile(t, active, "nested/additional.hpp", "included content")
	assertWorkspaceFile(t, active, "mission.sqm", "editor data")
}

func workspaceJSON[T any](t *testing.T, output string) T {
	t.Helper()
	var value T
	if err := json.Unmarshal([]byte(output), &value); err != nil {
		t.Fatalf("cannot read command JSON %q: %v", output, err)
	}
	return value
}

func writeWorkspaceFile(t *testing.T, root, name, body string) {
	t.Helper()
	full := filepath.Join(root, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(full), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
}

func assertWorkspaceFile(t *testing.T, root, name, want string) {
	t.Helper()
	got, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(name)))
	if err != nil || string(got) != want {
		t.Fatalf("read %q: got %q, want %q, err %v", name, got, want, err)
	}
}
