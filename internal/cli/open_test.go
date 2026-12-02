package cli_test

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/amterp/agentic-arma/internal/bridge/bridgetest"
	"github.com/amterp/agentic-arma/internal/bridge/protocol"
	"github.com/amterp/agentic-arma/internal/game"
	"github.com/amterp/agentic-arma/internal/winfs"
	"github.com/amterp/agentic-arma/internal/workspace"
)

type openedWorkspace struct {
	workspace.Mission
	PID          uint32 `json:"pid"`
	Outcome      string `json:"outcome"`
	Scenario     string `json:"scenario"`
	SettlingSave struct {
		Outcome string `json:"outcome"`
		Message string `json:"message"`
	} `json:"settling_save"`
	Message string `json:"message"`
}

func TestOpenWorkspaceInRunningEden(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		root := longTempDir(t)
		host, deps := launchFixture(t, root)
		ids := 0
		deps.NewID = func() string {
			ids++
			return "case" + strconv.Itoa(ids)
		}
		eden := &host.bridge.Eden
		profile := filepath.Join(root, "profile")
		eden.MissionsDir = filepath.Join(profile, "Users", eden.ProfileName, "missions")
		if err := os.MkdirAll(filepath.Dir(eden.MissionsDir), 0700); err != nil {
			t.Fatal(err)
		}
		saves := 0
		eden.OnSave = func() {
			saves++
			writeWorkspaceFile(t, eden.MissionDir, "mission.sqm", "save "+strconv.Itoa(saves))
		}
		runFrames(t, host, &deps)
		run := func(code int, args ...string) (string, string) {
			t.Helper()
			return runLaunchCommand(t, deps, code, append(args, "--workspace-root", filepath.Join(root, "workspaces"))...)
		}
		create := func(name, terrain string) workspace.Mission {
			t.Helper()
			output, _ := run(0, "workspace", "new", name, terrain)
			return workspaceJSON[workspace.Mission](t, output)
		}
		open := func(code int, name string, flags ...string) openedWorkspace {
			t.Helper()
			output, _ := run(code, append([]string{"open", name}, flags...)...)
			return workspaceJSON[openedWorkspace](t, output)
		}
		refuse := func(want string, args ...string) {
			t.Helper()
			if _, diagnostic := run(1, args...); !strings.Contains(diagnostic, want) {
				t.Fatalf("%v: got %q, want %q", args, diagnostic, want)
			}
		}
		checkMission := func(want workspace.Mission) {
			t.Helper()
			if !sameFile(t, filepath.Join(eden.MissionDir, "mission.sqm"), want.MissionPath) {
				t.Fatalf("Eden holds %s, want %s", eden.MissionDir, want.MissionPath)
			}
		}
		linkPath := func(mission workspace.Mission) string {
			t.Helper()
			copyDir := filepath.Dir(mission.MissionPath)
			copyID := strings.TrimPrefix(filepath.Base(filepath.Dir(copyDir)), "copy-")
			return filepath.Join(eden.MissionsDir, "aarma-"+mission.Workspace+"-"+copyID+filepath.Ext(copyDir))
		}

		first := create("first", "VR")
		second := create("second", "Stratis")
		host.appears = startedProcess(root, bridgetest.PID)
		run(0, "launch", "--workspace", first.Workspace, "--profile-dir", profile)
		calls := host.calls.String()
		refuse("use `aarma open second` in Eden with the same --workspace-root", "launch", "--workspace", second.Workspace)
		if host.calls.String() != calls {
			t.Fatal("launch acted on the running game")
		}
		checkMission(first)

		host.bridge.EditInEditor()
		refuse("Eden holds unsaved changes", "open", second.Workspace)
		already := open(0, first.Workspace)
		if already.Outcome != "already_open" || already.SettlingSave.Outcome != "not_saved" {
			t.Fatalf("open the selected mission while dirty: %+v", already)
		}
		refuse("Eden holds unsaved changes", "open", second.Workspace)
		checkMission(first)
		run(0, "save", "--workspace", first.Workspace)
		firstBytes, err := os.ReadFile(first.MissionPath)
		if err != nil {
			t.Fatal(err)
		}

		writeWorkspaceFile(t, eden.MissionsDir, filepath.Base(linkPath(second)), "unrelated profile entry")
		if _, diagnostic := run(3, "open", second.Workspace); !strings.Contains(diagnostic, filepath.Base(linkPath(second))) {
			t.Fatalf("open with a link name collision: %s", diagnostic)
		}
		assertWorkspaceFile(t, eden.MissionsDir, filepath.Base(linkPath(second)), "unrelated profile entry")
		checkMission(first)
		// Create a third workspace so the colliding entry can stay where it was.
		target := create("target", "Stratis")
		eden.OpenStalls = true
		stalled := open(4, target.Workspace, "--timeout", "2s")
		if stalled.Outcome != "indeterminate" || stalled.PID != bridgetest.PID || stalled.MissionPath != target.MissionPath ||
			!strings.Contains(stalled.Message, "Check the mission Eden has open") {
			t.Fatalf("stalled open: %+v", stalled)
		}
		checkMission(first)
		if !sameFile(t, filepath.Join(linkPath(target), "mission.sqm"), target.MissionPath) {
			t.Fatal("open removed the link after a load it could not confirm")
		}
		eden.OpenStalls = false
		host.bridge.Open(linkPath(target))
		late := open(0, target.Workspace)
		if late.Outcome != "already_open" || late.RevisionSHA256 != target.RevisionSHA256 ||
			!strings.Contains(late.SettlingSave.Message, "aarma save --workspace target") {
			t.Fatalf("retry after a delayed load: %+v", late)
		}
		launchCopy := first
		missionsDir := eden.MissionsDir
		eden.MissionsDir = filepath.Join(root, "other-missions")
		refuse("the game's loader refused", "open", first.Workspace)
		eden.MissionsDir = missionsDir
		copiesDir := filepath.Dir(filepath.Dir(filepath.Dir(first.MissionPath)))
		if copies, err := os.ReadDir(copiesDir); err != nil || len(copies) != 1 {
			t.Fatalf("a refused return left a staged copy behind: %v, %v", copies, err)
		}
		checkMission(target)

		nextID := deps.NewID
		deps.NewID = func() string {
			time.Sleep(2 * time.Second)
			writeWorkspaceFile(t, filepath.Dir(first.MissionPath), "mission.sqm", "changed after timeout")
			return nextID()
		}
		if _, diagnostic := run(3, "open", first.Workspace, "--timeout", "1s"); !strings.Contains(diagnostic, "context deadline exceeded") {
			t.Fatalf("open with its deadline exceeded while staging: %s", diagnostic)
		}
		deps.NewID = nextID
		writeWorkspaceFile(t, filepath.Dir(first.MissionPath), "mission.sqm", string(firstBytes))
		if copies, err := os.ReadDir(copiesDir); err != nil || len(copies) != 1 {
			t.Fatalf("a timed out stage left a copy behind: %v, %v", copies, err)
		}
		checkMission(target)

		eden.OpenStalls = true
		stalledReturn := open(4, first.Workspace, "--timeout", "2s")
		if stalledReturn.MissionPath == "" || stalledReturn.MissionPath == launchCopy.MissionPath {
			t.Fatalf("open should stage a fresh copy when returning to the launch mission: %+v", stalledReturn)
		}
		if got, err := os.ReadFile(stalledReturn.MissionPath); err != nil || string(got) != string(firstBytes) {
			t.Fatalf("open did not keep the staged copy after the stall: %q, %v", got, err)
		}
		output, _ := run(0, "workspace", "list")
		for _, mission := range workspaceJSON[[]workspace.Mission](t, output) {
			if mission.Workspace == first.Workspace && mission.MissionPath != launchCopy.MissionPath {
				t.Fatalf("open selected a copy Eden was not seen to load: %+v", mission)
			}
		}
		eden.OpenStalls = false
		reopened := open(0, first.Workspace)
		if reopened.MissionPath == launchCopy.MissionPath || reopened.SettlingSave.Outcome != "saved" {
			t.Fatalf("return to the launch mission using a fresh copy: %+v", reopened)
		}
		if got, err := os.ReadFile(launchCopy.MissionPath); err != nil || string(got) != string(firstBytes) {
			t.Fatalf("return to the launch mission changed the old copy: %q, %v", got, err)
		}
		first = reopened.Mission
		checkMission(first)

		opened := open(0, target.Workspace)
		if opened.Outcome != "opened" || opened.PID != bridgetest.PID ||
			opened.MissionPath != target.MissionPath || opened.RevisionSHA256 == target.RevisionSHA256 ||
			opened.SettlingSave.Outcome != "saved" {
			t.Fatalf("open the selected mission and settle its revision: %+v", opened)
		}
		checkMission(target)
		output, _ = run(0, "workspace", "list")
		for _, mission := range workspaceJSON[[]workspace.Mission](t, output) {
			if mission.Workspace == target.Workspace && mission != opened.Mission {
				t.Fatalf("opened mission differs from the selected copy on disk: %+v, %+v", opened.Mission, mission)
			}
		}
		back := open(0, first.Workspace)
		if back.Outcome != "opened" || back.PID != opened.PID || back.MissionPath != first.MissionPath {
			t.Fatalf("open the first workspace again: %+v", back)
		}
		checkMission(first)

		// A loader refusal after a link is reused must leave it in place.
		targetLink := linkPath(target)
		eden.MissionsDir = filepath.Join(root, "other-missions")
		refuse("the game's loader refused", "open", target.Workspace)
		if !sameFile(t, filepath.Join(targetLink, "mission.sqm"), target.MissionPath) {
			t.Fatal("a refused open removed an existing link")
		}
		eden.MissionsDir = missionsDir
		checkMission(first)
		race := create("race", "VR")
		deps.Files.Link = func(link, target string) error {
			host.bridge.EditInEditor()
			return winfs.Link(link, target)
		}
		deps.Files.Unlink = winfs.Unlink
		refuse("the game rejected eden_open_mission", "open", race.Workspace)
		if _, err := os.Lstat(linkPath(race)); !os.IsNotExist(err) {
			t.Fatalf("a rejected open left its new link behind: %v", err)
		}
		checkMission(first)
		run(0, "save", "--workspace", first.Workspace)
		deps.Files.Link = nil

		run(0, "checkpoint", "create", first.Workspace, "baseline")
		restoredJSON, _ := run(0, "restore", first.Workspace, "baseline")
		restored := workspaceJSON[copyResult](t, restoredJSON)
		host.bridge.Open(filepath.Dir(first.MissionPath))
		reselected := open(0, first.Workspace)
		if reselected.Outcome != "opened" || reselected.MissionPath != restored.MissionPath {
			t.Fatalf("open from an older copy of the same workspace: %+v", reselected)
		}
		checkMission(restored.Mission)
		if host.calls.String() != calls {
			t.Fatal("open started or stopped a process")
		}
	})
}

func TestOpenWorkspaceOutsideEden(t *testing.T) {
	for _, tc := range []struct {
		name string
		mode protocol.Mode
		pid  string
		code int
		want string
	}{
		{name: "running preview", mode: protocol.Preview, code: 1, want: "aarma preview end"},
		{name: "debriefing", mode: protocol.Debrief, code: 1, want: "aarma preview end"},
		{name: "standalone mission", mode: protocol.SinglePlay, code: 1, want: "return to Eden at the desktop"},
		{name: "main menu", mode: bridgetest.MainMenu, code: 3, want: "Enter Eden at the desktop"},
		{name: "wrong PID", mode: bridgetest.MainMenu, pid: "43", code: 3, want: "No game for this user has PID 43"},
		{name: "no game", mode: bridgetest.MainMenu, code: 3, want: "Start it with `aarma launch --workspace next`"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				root := longTempDir(t)
				host, deps := launchFixture(t, root)
				if tc.name != "no game" {
					host.games = []game.Process{*startedProcess(root, bridgetest.PID)}
				}
				host.bridge.Enter(tc.mode)
				runFrames(t, host, &deps)
				runLaunchCommand(t, deps, 0, "workspace", "new", "next", "VR")
				args := []string{"open", "next"}
				if tc.pid != "" {
					args = append(args, "--pid", tc.pid)
				}
				if _, diagnostic := runLaunchCommand(t, deps, tc.code, args...); !strings.Contains(diagnostic, tc.want) {
					t.Fatalf("got %q, want %q", diagnostic, tc.want)
				}
				if mode, _ := host.bridge.State(); mode != tc.mode || host.calls.Len() != 0 {
					t.Fatalf("game changed after open was refused: %s %q", mode, host.calls.String())
				}
			})
		})
	}
}
