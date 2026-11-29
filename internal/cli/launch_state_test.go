package cli_test

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/amterp/agentic-arma/internal/bridge/bridgetest"
	"github.com/amterp/agentic-arma/internal/cli"
	"github.com/amterp/agentic-arma/internal/game"
	"github.com/amterp/agentic-arma/internal/gamelog"
	"github.com/amterp/agentic-arma/internal/workspace"
)

type recordedLog struct {
	gamelog.Page
	Launch *struct {
		State                string `json:"state"`
		PID                  uint32 `json:"pid"`
		CreatedFiletime100ns uint64 `json:"created_filetime_100ns,string"`
		Play                 bool   `json:"play"`
		ManagedProfile       bool   `json:"managed_profile"`
	} `json:"launch"`
}

func TestLogUsesLastAcceptedLaunch(t *testing.T) {
	root := t.TempDir()
	host, deps := launchFixture(t, root)
	custom := filepath.Join(root, "custom profile")
	second := filepath.Join(root, "second profile")
	own := filepath.Join(root, "local", "Arma 3")
	fallback := filepath.Join(root, "local", "aarma", "profile")
	play := filepath.Join(root, "local", "aarma", "play-profile")
	for dir, content := range map[string]string{custom: "first\n", second: "second\n", own: "own\n", fallback: "fallback\n", play: "play\n"} {
		writeWorkspaceFile(t, dir, "fixture.RPT", content)
	}
	run := func(code int, args ...string) string {
		t.Helper()
		output, _ := runLaunchCommand(t, deps, code, args...)
		return output
	}
	log := func(args ...string) recordedLog {
		t.Helper()
		return workspaceJSON[recordedLog](t, run(0, append([]string{"log", "--from-byte", "0"}, args...)...))
	}
	if page := log(); page.ProfileDir != fallback || page.Launch != nil {
		t.Fatalf("missing record: %+v", page)
	}
	host.appears = startedProcess(root, 42)
	run(0, "launch", "--profile-dir", custom)
	page := log()
	if page.ProfileSource != "last_launch" || page.ProfileDir != custom ||
		page.Launch == nil || page.Launch.State != "started" || page.Launch.PID != 42 ||
		page.Launch.CreatedFiletime100ns != host.appears.CreatedTicks {
		t.Fatalf("custom launch: %+v", page)
	}

	host.appears = nil
	run(1, "launch", "--profile-dir", second, "--wait-seconds", "1")
	page = log()
	if page.ProfileDir != second || page.Launch == nil || page.Launch.State != "indeterminate" || page.Launch.PID != 0 {
		t.Fatalf("unconfirmed launch: %+v", page)
	}
	host.registerErr = errors.New("refused")
	run(1, "launch", "--profile-dir", custom)
	if page := log(); page.ProfileDir != second {
		t.Fatalf("refused launch replaced the accepted record: %+v", page)
	}
	if page := log("--profile-dir", custom); page.ProfileDir != custom || page.Launch != nil {
		t.Fatalf("explicit profile override: %+v", page)
	}
	if page := log("--own-profile"); page.ProfileDir != own || page.Launch != nil {
		t.Fatalf("own profile override: %+v", page)
	}
	host.registerErr = nil
	host.taskRan = false
	host.appears = startedProcess(root, 43)
	run(0, "launch", "--own-profile")
	if page := log(); page.ProfileDir != own || page.Launch == nil || page.Launch.PID != 43 || page.Launch.Play {
		t.Fatalf("own-profile launch: %+v", page)
	}
	host.taskRan = false
	host.appears = startedProcess(root, 44)
	run(0, "launch", "--play")
	if page := log(); page.ProfileDir != own || page.Launch == nil || page.Launch.PID != 44 || !page.Launch.Play || page.Launch.ManagedProfile {
		t.Fatalf("play launch: %+v", page)
	}
	host.taskRan = false
	host.appears = startedProcess(root, 45)
	run(0, "launch", "--play", "--play-profile")
	if page := log(); page.ProfileDir != play || page.Launch == nil || page.Launch.PID != 45 || !page.Launch.Play {
		t.Fatalf("play-profile launch: %+v", page)
	}
}

func TestLaunchRejectsNonActiveWorkspacePaths(t *testing.T) {
	root := t.TempDir()
	host, deps := launchFixture(t, root)
	source := filepath.Join(root, "fixture.VR")
	writeWorkspaceFile(t, source, "mission.sqm", "fixture")
	workspaceRoot := filepath.Join(root, "local", "aarma", "workspaces")
	output, _ := runLaunchCommand(t, deps, 0, "workspace", "create", "lap", source)
	active := workspaceJSON[workspace.Mission](t, output)
	output, _ = runLaunchCommand(t, deps, 0, "checkpoint", "create", "lap", "before")
	saved := workspaceJSON[workspace.Checkpoint](t, output)
	runLaunchCommand(t, deps, 1, "launch", source)
	runLaunchCommand(t, deps, 1, "launch", "--allow-original-mission", saved.MissionPath)
	if host.calls.Len() != 0 {
		t.Fatalf("a refused launch registered a task: %s", host.calls.String())
	}

	// An already-running game is the first host-side check reached after mission admission.
	host.games = []game.Process{*startedProcess(root, 42)}
	for _, args := range [][]string{
		{"launch", "--workspace", "lap"}, {"launch", active.MissionPath},
		{"launch", "--allow-original-mission", source},
	} {
		_, diagnostic := runLaunchCommand(t, deps, 1, args...)
		if !strings.Contains(diagnostic, "a game is already running") {
			t.Errorf("launch rejected %v before reaching the host: %s", args, diagnostic)
		}
	}

	store := workspace.Store{RootDir: workspaceRoot, NewID: func() string { return "restored" }}
	staged, err := store.Restore(t.Context(), "lap", "before", func(context.Context, workspace.Candidate) error {
		return errors.New("no confirmation")
	})
	if err == nil || staged.MissionPath == "" {
		t.Fatalf("expected an unconfirmed candidate: %+v, %v", staged, err)
	}
	_, diagnostic := runLaunchCommand(t, deps, 1, "launch", staged.MissionPath)
	if !strings.Contains(diagnostic, "active mission") {
		t.Fatalf("launch admitted the staged copy: %s", diagnostic)
	}
}

func TestWindowsWorkspaceLaunchAcceptsMissionFilenameCase(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("checks Windows mission filename spelling")
	}
	root := t.TempDir()
	host, deps := launchFixture(t, root)
	source := filepath.Join(root, "Fixture.VR")
	writeWorkspaceFile(t, source, "MISSION.SQM", "fixture")
	output, _ := runLaunchCommand(t, deps, 0, "workspace", "create", "lap", source)
	created := workspaceJSON[workspace.Mission](t, output)
	output, _ = runLaunchCommand(t, deps, 0, "workspace", "list")
	list := workspaceJSON[[]workspace.Mission](t, output)
	if len(list) != 1 || list[0] != created {
		t.Fatalf("workspace commands disagreed about the active mission: %v, %v", created, list)
	}
	host.games = []game.Process{*startedProcess(root, 42)}
	for _, args := range [][]string{
		{"launch", "--workspace", "lap"},
		{"launch", created.MissionPath},
		{"launch", strings.ToUpper(created.MissionPath)},
		{"launch", filepath.Dir(created.MissionPath)},
	} {
		_, diagnostic := runLaunchCommand(t, deps, 1, args...)
		if !strings.Contains(diagnostic, "a game is already running") {
			t.Errorf("launch rejected %v before reaching the host: %s", args, diagnostic)
		}
	}
}

func launchFixture(t *testing.T, root string) (*fakeHost, cli.Dependencies) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(root, "tools", "@aarma"), 0700); err != nil {
		t.Fatal(err)
	}
	writeWorkspaceFile(t, root, "game/arma3_x64.exe", "")
	host := &fakeHost{
		bridge: bridgetest.NewGame(), root: root, now: time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC),
		session: game.Session{ID: 1, LoggedOn: true, UserSID: "S-1-5-21-1000", SteamRunning: true},
	}
	deps := cli.Dependencies{
		Game: host, CacheDir: func() (string, error) { return filepath.Join(root, "cache"), nil },
		NewID: func() string { return "case" }, Bridge: host.bridge.Client(),
		Clock: game.Clock{
			Sleep: func(ctx context.Context, duration time.Duration) error {
				host.now = host.now.Add(duration)
				return ctx.Err()
			},
			Now: func() time.Time { return host.now },
		},
	}
	return host, deps
}

func startedProcess(root string, pid uint32) *game.Process {
	return &game.Process{PID: pid, Session: 1, Image: filepath.Join(root, "game", game.ExecutableName),
		OwnerSID: "S-1-5-21-1000", CreatedTicks: 134_295_870_280_000_001}
}

func runLaunchCommand(t *testing.T, deps cli.Dependencies, wantCode int, args ...string) (output, diagnostic string) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	code := cli.Run(t.Context(), args, &stdout, &stderr, deps)
	if code != wantCode {
		t.Fatalf("%v exited %d, want %d. stdout=%s stderr=%s", args, code, wantCode, &stdout, &stderr)
	}
	return stdout.String(), stderr.String()
}
