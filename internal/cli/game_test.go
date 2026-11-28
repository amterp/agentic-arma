package cli_test

import (
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/amterp/agentic-arma/internal/cli"
	"github.com/amterp/agentic-arma/internal/game"
	snap "github.com/amterp/go-snap"
)

// TestGame runs launch, stop and close-window against a scripted machine.
// Each case's HOST section sets what the machine looks like; CALLS records
// everything the command asked it to change.
func TestGame(t *testing.T) {
	t.Setenv("RA_COLOR", "never")
	suite := snap.Suite{
		Inputs:  []snap.Input{{Name: "ARGS", List: true, Quoted: true}, {Name: "HOST", List: true}},
		Outputs: []snap.Output{{Name: "STDOUT"}, {Name: "STDERR"}, {Name: "CALLS"}, {Name: "EXIT", Int: true}},
		Run:     runGameCase,
	}
	snap.Run(t, "testdata/game", &suite)
}

func runGameCase(t *testing.T, c *snap.Case) {
	root := t.TempDir()
	for _, dir := range []string{"tools/@aarma", "mods/@one", "mods/@two words é", "mods/@semi;colon", "missions/fixture.VR", "local"} {
		if err := os.MkdirAll(filepath.Join(root, filepath.FromSlash(dir)), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	for _, file := range []string{"game/arma3_x64.exe", "elsewhere/arma3_x64.exe", "tools/aarma.exe", "missions/fixture.VR/mission.sqm", "missions/fixture.VR/init.sqf"} {
		path := filepath.Join(root, filepath.FromSlash(file))
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	t.Chdir(root)

	host := &fakeHost{root: root, session: game.Session{ID: 1, LoggedOn: true, UserSID: "S-1-5-21-1000", SteamRunning: true}, closeCode: game.ClosePosted, exitsWhenAsked: true}
	for _, line := range c.List("HOST") {
		host.script(t, strings.Fields(line))
	}
	if host.appears != nil {
		gameDir := "game"
		if args := c.List("ARGS"); slices.Contains(args, "--game-dir") {
			gameDir = args[slices.Index(args, "--game-dir")+1]
		}
		host.appears.Image = filepath.Join(root, gameDir, game.ExecutableName)
	}
	deps := cli.Dependencies{
		Game: host,
		Clock: game.Clock{
			Sleep: func(_ context.Context, d time.Duration) error { host.now = host.now.Add(d); return nil },
			Now:   func() time.Time { return host.now },
		},
		Env:   func(string) string { return "" },
		NewID: func() string { return "id1" },
	}
	var stdout, stderr bytes.Buffer
	code := cli.Run(t.Context(), c.List("ARGS"), &stdout, &stderr, deps)
	clean := func(s string) string { return strings.ReplaceAll(s, root, "<ROOT>") }
	c.Out("STDOUT", clean(stdout.String()))
	c.Out("STDERR", clean(stderr.String()))
	c.Out("CALLS", clean(host.calls.String()))
	c.OutInt("EXIT", code)
}

type fakeHost struct {
	root    string
	now     time.Time
	calls   strings.Builder
	session game.Session

	sessionErr, lockErr, registerErr, deleteErr, openErr error
	noRegistry                                           bool
	games                                                []game.Process
	appears                                              *game.Process
	appearsAfter, gamesCalls                             int
	taskRan                                              bool
	actionCode                                           *uint32
	closeCode                                            int
	closeUnfinished                                      bool
	exitsWhenAsked                                       bool
}

func (h *fakeHost) script(t *testing.T, words []string) {
	t.Helper()
	number := func(i int) uint32 {
		n, err := strconv.Atoi(words[i])
		if err != nil {
			t.Fatalf("HOST line %q: %v", strings.Join(words, " "), err)
		}
		return uint32(n)
	}
	switch strings.Join(words[:2], " ") {
	case "desktop nobody":
		h.session = game.Session{ID: 1}
	case "desktop other-user":
		h.session.UserSID = "S-1-5-21-2000"
	case "desktop unknown":
		h.sessionErr = errors.New("access is denied")
	case "desktop no-steam":
		h.session.SteamRunning = false
	case "registry empty":
		h.noRegistry = true
	case "lock busy":
		h.lockErr = errors.New("timed out waiting for it")
	case "game running", "game elsewhere", "game other-user":
		process := game.Process{PID: number(2), Session: number(3), CreatedTicks: 100 + uint64(number(2)),
			Image: filepath.Join(h.root, "game", game.ExecutableName), OwnerSID: "S-1-5-21-1000"}
		switch words[1] {
		case "elsewhere":
			process.Image = filepath.Join(h.root, "elsewhere", game.ExecutableName)
		case "other-user":
			process.OwnerSID = "S-1-5-21-2000"
		}
		h.games = append(h.games, process)
	case "game appears":
		h.appears = &game.Process{PID: number(2), Session: number(3), CreatedTicks: 900, OwnerSID: "S-1-5-21-1000"}
		h.appearsAfter = int(number(4))
	case "task exists":
		h.registerErr = game.ErrTaskExists
	case "task refused":
		h.registerErr = errors.New("access is denied")
	case "task undeletable":
		h.deleteErr = errors.New("access is denied")
	case "task exit-code":
		code := number(2)
		h.actionCode = &code
	case "close result":
		h.closeCode = int(number(2))
	case "close unfinished":
		h.closeUnfinished = true
	case "game ignores-close":
		h.exitsWhenAsked = false
	case "game replaced":
		h.openErr = game.ErrNotSameProcess
	default:
		t.Fatalf("unknown HOST line %q", strings.Join(words, " "))
	}
}

func (h *fakeHost) Lock(context.Context) (func(), error) {
	return func() {}, h.lockErr
}

func (h *fakeHost) UserSID() (string, error) { return "S-1-5-21-1000", nil }

func (h *fakeHost) DesktopSession(context.Context) (game.Session, error) {
	return h.session, h.sessionErr
}

func (h *fakeHost) Processes(_ context.Context, _ string) ([]game.Process, error) {
	found := append([]game.Process(nil), h.games...)
	if h.taskRan && h.appears != nil {
		h.gamesCalls++
		if h.gamesCalls > h.appearsAfter {
			found = append(found, *h.appears)
		}
	}
	return found, nil
}

func (h *fakeHost) Open(process game.Process) (game.Handle, error) {
	if h.openErr != nil {
		return nil, h.openErr
	}
	return &fakeHandle{host: h, process: process}, nil
}

func (h *fakeHost) RunTask(_ context.Context, name, definition string, session uint32) (game.TaskRun, error) {
	if h.registerErr != nil {
		fmt.Fprintf(&h.calls, "register task %s: refused\n", name)
		return nil, h.registerErr
	}
	var task struct {
		Principal struct {
			UserID    string `xml:"UserId"`
			LogonType string
			RunLevel  string
		} `xml:"Principals>Principal"`
		Triggers *struct{}
		Actions  []struct {
			Command, Arguments, WorkingDirectory string
		} `xml:"Actions>Exec"`
	}
	if err := xml.Unmarshal([]byte(strings.Replace(definition, `encoding="UTF-16"`, "", 1)), &task); err != nil {
		return nil, fmt.Errorf("the task definition is not valid XML: %w", err)
	}
	fmt.Fprintf(&h.calls, "register and run task %s in session %d: user %s, %s, %s, triggers %v, actions %d\n",
		name, session, task.Principal.UserID, task.Principal.LogonType, task.Principal.RunLevel, task.Triggers != nil, len(task.Actions))
	for _, action := range task.Actions {
		fmt.Fprintf(&h.calls, "  command: %s\n  arguments: %s\n  directory: %s\n", action.Command, action.Arguments, action.WorkingDirectory)
	}
	h.taskRan = true
	return &fakeTask{host: h, name: name, closes: strings.HasPrefix(name, "aarma-close-")}, nil
}

func (h *fakeHost) GameDir() (string, error) {
	if h.noRegistry {
		return "", errors.New("no registry value")
	}
	return filepath.Join(h.root, "game"), nil
}

func (h *fakeHost) Executable() (string, error) {
	return filepath.Join(h.root, "tools", "aarma.exe"), nil
}
func (h *fakeHost) LocalAppData() (string, error) { return filepath.Join(h.root, "local"), nil }

func (h *fakeHost) CloseMainWindow(process game.Process) int {
	fmt.Fprintf(&h.calls, "close main window of pid %d created %d image %s\n", process.PID, process.CreatedTicks, process.Image)
	return h.closeCode
}

type fakeTask struct {
	host   *fakeHost
	name   string
	closes bool
}

func (task *fakeTask) ExitCode(context.Context, time.Duration) (uint32, bool, error) {
	if task.closes {
		return uint32(task.host.closeCode), !task.host.closeUnfinished, nil
	}
	if task.host.actionCode != nil {
		return *task.host.actionCode, true, nil
	}
	return 0, false, nil
}

func (task *fakeTask) Delete() error {
	if task.host.deleteErr != nil {
		fmt.Fprintf(&task.host.calls, "delete task %s: refused\n", task.name)
		return task.host.deleteErr
	}
	fmt.Fprintf(&task.host.calls, "delete task %s\n", task.name)
	return nil
}

type fakeHandle struct {
	host    *fakeHost
	process game.Process
	ended   bool
}

func (handle *fakeHandle) Wait(_ context.Context, limit time.Duration) (bool, error) {
	if handle.ended || (handle.host.exitsWhenAsked && handle.host.taskRan && handle.host.closeCode == game.ClosePosted) {
		handle.host.now = handle.host.now.Add(2500 * time.Millisecond)
		return true, nil
	}
	handle.host.now = handle.host.now.Add(limit)
	return false, nil
}

func (handle *fakeHandle) End() error {
	fmt.Fprintf(&handle.host.calls, "end process %d\n", handle.process.PID)
	handle.ended = true
	return nil
}

func (handle *fakeHandle) Close() {}
