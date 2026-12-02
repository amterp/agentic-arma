package cli_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/amterp/agentic-arma/internal/bridge/bridgetest"
	"github.com/amterp/agentic-arma/internal/bridge/client"
	"github.com/amterp/agentic-arma/internal/bridge/transport"
	"github.com/amterp/agentic-arma/internal/game"
	"github.com/amterp/agentic-arma/internal/workspace"
)

func TestParallelLaunchOwnsOneProfileAndWorkspacePerGame(t *testing.T) {
	synctest.Test(t, testParallelLaunch)
}

func testParallelLaunch(t *testing.T) {
	root := longTempDir(t)
	host, deps := launchFixture(t, root)
	primary := host.bridge
	secondary := bridgetest.NewGame()
	otherPID := uint32(77)
	bridge := deps.Bridge
	bridge.Dial = func(ctx context.Context, pid uint32) (transport.Conn, uint32, error) {
		if pid == otherPID {
			conn, _, err := secondary.Dial(ctx, bridgetest.PID)
			return conn, otherPID, err
		}
		return primary.Dial(ctx, pid)
	}
	deps.Bridge = bridge
	runFrames(t, &fakeHost{bridge: primary}, &deps)
	runFrames(t, &fakeHost{bridge: secondary}, &deps)
	id := 0
	deps.NewID = func() string {
		id++
		return "parallel-" + strconv.Itoa(id)
	}
	primaryProcess := startedProcess(root, bridgetest.PID)
	secondaryProcess := startedProcess(root, otherPID)
	firstProfile := filepath.Join(root, "agent profile")
	secondProfile := filepath.Join(root, "local", "aarma", "parallel", "profile-beta")
	for dir, body := range map[string]string{firstProfile: "first\n", secondProfile: "second\n"} {
		writeWorkspaceFile(t, dir, "fixture.RPT", body)
	}
	for _, item := range []struct {
		bridge *bridgetest.Game
		dir    string
	}{{primary, firstProfile}, {secondary, secondProfile}} {
		user := filepath.Join(item.dir, "Users", item.bridge.Eden.ProfileName)
		if err := os.MkdirAll(user, 0700); err != nil {
			t.Fatal(err)
		}
		item.bridge.Eden.MissionsDir = filepath.Join(user, "missions")
		item.bridge.Eden.OnScreenshot = func(file string) bool {
			path := filepath.Join(user, "Screenshots", filepath.FromSlash(strings.ReplaceAll(file, "\\", "/")))
			return os.MkdirAll(filepath.Dir(path), 0700) == nil && os.WriteFile(path, []byte(fixedPNG), 0600) == nil
		}
	}
	run := func(code int, args ...string) string {
		t.Helper()
		output, diagnostic := runLaunchCommand(t, deps, code, args...)
		if code == 0 {
			return output
		}
		return diagnostic
	}

	missions := make(map[string]workspace.Mission)
	for _, ws := range []string{"first", "second", "third", "idle"} {
		missions[ws] = workspaceJSON[workspace.Mission](t, run(0, "workspace", "new", ws, "VR"))
	}
	host.appears = primaryProcess
	run(0, "launch", "--play", "--workspace", "first", "--profile-dir", firstProfile)
	if got := workspaceJSON[client.Status](t, run(0, "status")); got.PID != primaryProcess.PID {
		t.Fatalf("a lone play launch must remain reachable without --pid: %+v", got)
	}
	primaryRecordPath := filepath.Join(root, "local", "aarma", "last-launch.json")
	primaryRecord, err := os.ReadFile(primaryRecordPath)
	if err != nil {
		t.Fatal(err)
	}
	host.games = []game.Process{*primaryProcess}
	host.bridge, host.appears, host.taskRan = secondary, secondaryProcess, false

	calls := host.calls.String()
	for _, args := range [][]string{
		{"launch", "--workspace", "second"},
		{"launch", "--parallel", "gamma", "--workspace", "first"},
	} {
		run(1, args...)
	}
	if host.calls.String() != calls {
		t.Fatal("a refused launch registered a task")
	}
	run(0, "launch", "--parallel", "beta", "--workspace", "second")

	newRecord, err := os.ReadFile(primaryRecordPath)
	if err != nil || !bytes.Equal(newRecord, primaryRecord) {
		t.Fatalf("parallel launch replaced the primary record: %s, %v", newRecord, err)
	}
	type inventoryRow struct {
		PID      uint32
		Parallel string
		Play     bool
	}
	list := workspaceJSON[[]inventoryRow](t, run(0, "games"))
	if len(list) != 2 || list[0].PID != primaryProcess.PID || !list[0].Play ||
		list[1].PID != secondaryProcess.PID || list[1].Parallel != "beta" {
		t.Fatalf("unexpected game inventory: %+v", list)
	}

	aPID, bPID := fmt.Sprint(primaryProcess.PID), fmt.Sprint(secondaryProcess.PID)
	for _, tc := range []struct {
		args []string
		code int
	}{
		{[]string{"status"}, 3},
		{[]string{"exec", "1"}, 3},
		{[]string{"screenshot"}, 3},
		{[]string{"playthrough", "watch", "--wait", "1s"}, 3},
		{[]string{"log"}, 3},
		{[]string{"stop", "--no-kill"}, 1},
	} {
		if message := run(tc.code, tc.args...); !strings.Contains(message, "pids "+aPID+", "+bPID) {
			t.Errorf("%v did not list both candidates: %s", tc.args, message)
		}
	}
	if message := run(1, "open", "first", "--pid", bPID); !strings.Contains(message, "held by pid "+aPID) {
		t.Fatalf("open did not honor the claim: %s", message)
	}
	deps.Files.WriteLocked = func(path string) (bool, error) { return path == missions["third"].MissionPath, nil }
	if message := run(1, "open", "third", "--pid", bPID); !strings.Contains(message, "mission file is already held open") {
		t.Fatalf("open accepted a workspace locked by a game with no claim: %s", message)
	}
	deps.Files.WriteLocked = nil
	run(0, "open", "third", "--pid", bPID)
	if message := run(1, "open", "second", "--pid", aPID); !strings.Contains(message, "held by pid "+bPID) {
		t.Fatalf("open released the workspace before the game exited: %s", message)
	}

	source := filepath.Join(root, "stage")
	writeWorkspaceFile(t, source, "init.sqf", "probe = true;")
	if result := workspaceJSON[copyResult](t, run(0, "sync", "idle", source)); result.OpenedInGame {
		t.Fatalf("sync opened an idle workspace in a different game: %+v", result)
	}
	run(0, "checkpoint", "create", "idle", "after")
	if result := workspaceJSON[copyResult](t, run(0, "restore", "idle", "after")); result.OpenedInGame {
		t.Fatalf("restore opened an idle workspace in a different game: %+v", result)
	}
	run(0, "sync", "third", source, "--pid", bPID)

	report := workspaceJSON[recordedLog](t, run(0, "log", "--pid", bPID, "--from-byte", "0"))
	if report.ProfileDir != secondProfile || report.Launch == nil || report.Launch.PID != otherPID {
		t.Fatalf("log used the wrong profile: %+v", report)
	}
	capture := workspaceJSON[struct{ File string }](t, run(0, "screenshot", "--pid", bPID))
	if rel, err := filepath.Rel(secondProfile, capture.File); err != nil || strings.HasPrefix(rel, "..") {
		t.Fatalf("screenshot escaped the target profile: %q", capture.File)
	}
	run(0, "screenshot", "--pid", aPID)
	if message := run(1, "launch", "--parallel", "beta", "--workspace", "idle"); !strings.Contains(message, "in use by pid "+bPID) {
		t.Fatalf("live profile was not protected: %s", message)
	}
	run(0, "stop", "--pid", bPID, "--kill")
	if calls := host.calls.String(); !strings.Contains(calls, "end process "+bPID) || strings.Contains(calls, "end process "+aPID) {
		t.Fatalf("stop did not use the named process handle: %s", calls)
	}

	// Windows no longer reports B's old process. A different process has
	// the same PID, so neither the name nor the workspace belongs to it.
	reused := *secondaryProcess
	reused.CreatedTicks++
	host.games = []game.Process{*primaryProcess, reused}
	host.appears, host.taskRan = nil, false
	if message := run(3, "log", "--pid", bPID); !strings.Contains(message, "no launch record") {
		t.Fatalf("log trusted a recycled PID: %s", message)
	}
	host.games = []game.Process{*primaryProcess}
	host.appears = startedProcess(root, 78)
	host.appears.PID = otherPID
	host.appears.CreatedTicks = reused.CreatedTicks + 1
	run(0, "launch", "--parallel", "beta", "--workspace", "second")
}

func TestParallelLaunchRetainsReservationsWhenStartIsUnknown(t *testing.T) {
	root := longTempDir(t)
	host, deps := launchFixture(t, root)
	n := 0
	deps.NewID = func() string { n++; return "case-" + strconv.Itoa(n) }
	for _, ws := range []string{"a", "b"} {
		runLaunchCommand(t, deps, 0, "workspace", "new", ws, "VR")
	}
	host.registerErr = errors.New("registration refused")
	runLaunchCommand(t, deps, 1, "launch", "--parallel", "one", "--workspace", "a")
	host.registerErr = nil
	host.taskPID = new(uint32)
	_, unknown := runLaunchCommand(t, deps, 1, "launch", "--parallel", "one", "--workspace", "a")
	for _, part := range []string{"workspace_claim:", "profile_reservation:", "aarma guide recover"} {
		if !strings.Contains(unknown, part) {
			t.Fatalf("launch did not report %q in its recovery instructions: %s", part, unknown)
		}
	}
	calls := host.calls.String()
	_, profileError := runLaunchCommand(t, deps, 1, "launch", "--parallel", "one", "--workspace", "b")
	_, workspaceError := runLaunchCommand(t, deps, 1, "launch", "--parallel", "two", "--workspace", "a")
	if !strings.Contains(profileError, "previous start") || !strings.Contains(workspaceError, "launch of unknown outcome") {
		t.Fatalf("uncertain reservations were not retained: profile=%s workspace=%s", profileError, workspaceError)
	}
	if calls != host.calls.String() {
		t.Fatal("an indeterminate retry registered a task")
	}
	late := startedProcess(root, bridgetest.PID)
	host.games = []game.Process{*late}
	_, statusError := runLaunchCommand(t, deps, 3, "status")
	_, stopError := runLaunchCommand(t, deps, 1, "stop", "--kill")
	for _, diagnostic := range []string{statusError, stopError} {
		if !strings.Contains(diagnostic, "unresolved parallel launch") || !strings.Contains(diagnostic, "--pid") {
			t.Fatalf("an unnamed command could have selected the unconfirmed process: %s", diagnostic)
		}
	}
	if host.calls.String() != calls {
		t.Fatal("an unnamed stop acted on the unconfirmed process")
	}
}

func TestSyncChecksForAGameThatStartedDuringStatus(t *testing.T) {
	root := longTempDir(t)
	host, deps := launchFixture(t, root)
	copyID := 0
	deps.NewID = func() string { copyID++; return "case-" + strconv.Itoa(copyID) }
	deps.Bridge.Dial = func(_ context.Context, _ uint32) (transport.Conn, uint32, error) {
		host.games = []game.Process{*startedProcess(root, bridgetest.PID)}
		return nil, 0, client.ErrUnavailable
	}
	source := filepath.Join(root, "stage")
	writeWorkspaceFile(t, source, "init.sqf", "probe = true;")
	output, _ := runLaunchCommand(t, deps, 0, "workspace", "new", "fixture", "VR")
	initial := workspaceJSON[workspace.Mission](t, output)
	_, diagnostic := runLaunchCommand(t, deps, 1, "sync", "fixture", source)
	if !strings.Contains(diagnostic, "a game is running") {
		t.Fatalf("sync did not see the new game: %s", diagnostic)
	}
	output, _ = runLaunchCommand(t, deps, 0, "workspace", "list")
	current := workspaceJSON[[]workspace.Mission](t, output)
	if len(current) != 1 || current[0] != initial {
		t.Fatalf("sync changed the selection while a game was starting: %+v", current)
	}
}

type processesAtCalls struct {
	game.Host
	calls int
	list  func(int) []game.Process
}

func (h *processesAtCalls) Processes(_ context.Context) ([]game.Process, error) {
	h.calls++
	return h.list(h.calls), nil
}

func TestScreenshotRejectsAReusedPIDAtProfileLookup(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		root := longTempDir(t)
		host, deps := launchFixture(t, root)
		original := startedProcess(root, bridgetest.PID)
		replacement := *original
		replacement.CreatedTicks++
		deps.Game = &processesAtCalls{Host: host, list: func(calls int) []game.Process {
			if calls <= 2 {
				return []game.Process{*original}
			}
			return []game.Process{replacement}
		}}
		writeWorkspaceFile(t, filepath.Join(root, "local", "aarma"), "last-launch.json",
			fmt.Sprintf(`{"version":1,"state":"started","requested_at":"2026-01-02T03:04:05Z","pid":%d,"created_filetime_100ns":"%d","managed_profile":true,"report_dir":%q}`,
				replacement.PID, replacement.CreatedTicks, filepath.Join(root, "replacement")))
		runFrames(t, host, &deps)
		_, diagnostic := runLaunchCommand(t, deps, 3, "screenshot", "--pid", strconv.FormatUint(uint64(original.PID), 10))
		if !strings.Contains(diagnostic, "selected game exited") || !strings.Contains(diagnostic, "Nothing was sent") {
			t.Fatalf("screenshot did not reject the replacement before capture: %s", diagnostic)
		}
	})
}

func TestWatchKeepsItsGameAcrossPIDReuse(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		root := longTempDir(t)
		host, deps := launchFixture(t, root)
		process := startedProcess(root, bridgetest.PID)
		host.games = []game.Process{*process}
		runFrames(t, host, &deps)
		sleep := deps.Clock.Sleep
		first := true
		deps.Clock.Sleep = func(ctx context.Context, duration time.Duration) error {
			if first {
				first = false
				host.games[0].CreatedTicks++
			}
			return sleep(ctx, duration)
		}
		out, _ := runLaunchCommand(t, deps, 0, "playthrough", "watch", "--wait", "20s")
		ended := workspaceJSON[struct{ Reason string }](t, out)
		if ended.Reason != "game_gone" {
			t.Fatalf("the watch outlived the process it selected: %s", out)
		}
	})
}
