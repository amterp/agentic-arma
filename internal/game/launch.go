package game

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/amterp/agentic-arma/internal/gamelog"
	"github.com/amterp/agentic-arma/internal/gameproc"
)

const pollInterval = 500 * time.Millisecond
const bridgePollInterval = time.Second

type LaunchOptions struct {
	Mission    string // a mission folder or its mission.sqm; empty for the main menu
	GameDir    string
	BridgeMod  string
	Mods       []string
	ProfileDir string
	OwnProfile bool
	// Play starts the game at full size for a person instead of in a window.
	Play bool
	// PlayProfile uses aarma's profile for playing instead of the default one.
	PlayProfile bool
	Parallel    bool
	Wait        time.Duration
	TaskID      string
	// Reserve runs under the launch mutex before the task is registered.
	// The returned function rolls back a start that was never accepted.
	Reserve func(requestedAt time.Time, task string, planned Launched, running []Process) (func() error, error)
	// BridgeReady asks the bridge in one process for its state. Nil means
	// the launch does not wait for it.
	BridgeReady  func(ctx context.Context, process Process) (BridgeState, error)
	BridgeWait   time.Duration
	RecordLaunch func(requestedAt time.Time, launched Launched) error
}

// BridgeState is what a bridge answered. Generation changes whenever the
// game enters a state, which makes the bridge forget the request it was
// about to serve.
type BridgeState struct {
	Mode, Generation string
}

type Launched struct {
	Process    Process
	Executable string
	Arguments  string
	ProfileDir string // empty when the player's own profile is used
	Play       bool
	Mods       []string
	Mission    string
	Warnings   []string
	// Bridge is the state the bridge settled in; empty if it was not waited for.
	Bridge       BridgeState
	BridgeWaited time.Duration
}

// ErrNoBridge means the game's process started and its bridge did not
// answer in time. The game is left running.
var ErrNoBridge = errors.New("the game started and its bridge did not answer")

// ErrIndeterminate means the task ran and no game process was seen in time.
// The game may still be starting, so the caller must not simply retry.
var ErrIndeterminate = errors.New("the game may or may not be starting")

type AlreadyRunning struct{ Processes []Process }

func (e *AlreadyRunning) Error() string {
	if len(e.Processes) == 1 {
		p := e.Processes[0]
		return fmt.Sprintf("a game is already running (pid %d, session %d). Use it, or end it with `aarma stop`", p.PID, p.Session)
	}
	return gameproc.Ambiguous(e.Processes).Error()
}

// ResolveExecutable finds the game's executable from the flag, or the
// install directory the game recorded on this machine.
func ResolveExecutable(host Host, gameDir string) (string, error) {
	if gameDir == "" {
		found, err := host.GameDir()
		if err != nil {
			return "", fmt.Errorf("could not find the Arma 3 install directory: %v. Pass --game-dir or set AARMA_GAME_DIR", err)
		}
		gameDir = found
	}
	executable, err := absolute(filepath.Join(gameDir, ExecutableName))
	if err != nil {
		return "", err
	}
	if !isFile(executable) {
		return "", fmt.Errorf("%s is not there. Pass the Arma 3 install directory with --game-dir or set AARMA_GAME_DIR", executable)
	}
	return executable, checkPath("the game directory", executable)
}

func Launch(ctx context.Context, host Host, clock Clock, options LaunchOptions) (Launched, error) {
	plan, err := planLaunch(host, options)
	if err != nil {
		return Launched{}, err
	}
	unlock, err := host.Lock(ctx)
	if err != nil {
		return Launched{}, fmt.Errorf("another launch by this user is in progress, or the launch lock could not be taken: %v. Nothing was started", err)
	}
	unlock = sync.OnceFunc(unlock)
	defer unlock()

	userSID, err := host.UserSID()
	if err != nil {
		return Launched{}, fmt.Errorf("could not read the current user's identity: %v. Nothing was started", err)
	}
	session, err := desktopSession(ctx, host, userSID)
	if err != nil {
		return Launched{}, err
	}
	if !session.SteamRunning {
		return Launched{}, fmt.Errorf("Steam is not running in the desktop session (session %d). The game needs it, and a game started without it makes Steam start where it has no window. Start Steam at the desktop and run launch again", session.ID)
	}
	processes, err := host.Processes(ctx)
	if err != nil {
		return Launched{}, fmt.Errorf("could not list running games: %v. Nothing was started", err)
	}
	running := gameproc.OwnedBy(processes, userSID)
	if !options.Parallel {
		var sameInstallation []Process
		for _, process := range running {
			if sameFile(process.Image, plan.Executable) {
				sameInstallation = append(sameInstallation, process)
			}
		}
		if len(sameInstallation) != 0 {
			return Launched{}, &AlreadyRunning{Processes: sameInstallation}
		}
	}
	taskName := "aarma-launch-" + options.TaskID
	requestedAt := clock.Now()
	var cancel func() error
	if options.Reserve != nil {
		cancel, err = options.Reserve(requestedAt, taskName, plan.Launched, running)
		if err != nil {
			return Launched{}, fmt.Errorf("reserve launch: %w. Nothing was started", err)
		}
	}
	rollback := func(cause error) error {
		if cancel != nil {
			cause = errors.Join(cause, cancel())
		}
		return cause
	}
	if plan.ProfileDir != "" {
		if err := os.MkdirAll(plan.ProfileDir, 0o700); err != nil {
			return Launched{}, rollback(fmt.Errorf("could not create the profile directory: %v. Nothing was started", err))
		}
	}

	task, err := host.RunTask(ctx, taskName, taskDefinition(userSID, plan.Executable, plan.Arguments, filepath.Dir(plan.Executable)), session.ID)
	if err != nil {
		if errors.Is(err, ErrTaskStartUnknown) {
			return plan.Launched, fmt.Errorf("%w: task %q: %v. Check the desktop and process list before retrying", ErrIndeterminate, taskName, err)
		}
		return Launched{}, rollback(fmt.Errorf("could not register and run the scheduled task %q that starts the game: %v. Nothing was started", taskName, err))
	}
	recordLaunch := func() {
		if options.RecordLaunch == nil {
			return
		}
		if err := options.RecordLaunch(requestedAt, plan.Launched); err != nil {
			plan.Warnings = append(plan.Warnings, fmt.Sprintf("could not record the launch: %v", err))
		}
	}
	if options.RecordLaunch != nil {
		recordLaunch()
	}
	// The task has done its work once its action has started, which it
	// has when it reports a process. Deleting it before the wait means a
	// launch that is interrupted while waiting leaves no task registered.
	actionPID := task.ActionPID()
	actionCode, actionEnded, actionErr := task.ExitCode(ctx, 0)
	if err := task.Delete(); err != nil {
		plan.Warnings = append(plan.Warnings, fmt.Sprintf("The scheduled task %q could not be deleted: %v. It has no trigger and will not run again on its own. Remove it with: schtasks /Delete /TN %s /F", taskName, err, taskName))
	}
	const checkFirst = "Before running launch again, look at the desktop or the process list for " + ExecutableName + ": launch refuses while a game of this user is running, and a game that is still starting is not listed yet"
	if actionPID == 0 {
		return plan.Launched, fmt.Errorf("%w: the task that starts it was told to run, and Task Scheduler did not say which process it started, so launch cannot tell its own game from one started another way and adopts none. %s", ErrIndeterminate, checkFirst)
	}
	process, appeared, waitErr := awaitGame(ctx, host, clock, plan.Executable, session.ID, actionPID, options.Wait, running)
	if !appeared {
		detail := fmt.Sprintf("its process (pid %d) was not a running game within %s", actionPID, options.Wait)
		if waitErr != nil {
			detail = fmt.Sprintf("watching for the game's process failed: %v", waitErr)
		}
		if actionErr == nil && actionEnded {
			detail += fmt.Sprintf("; the task's action ended with code %d", actionCode)
		}
		return plan.Launched, fmt.Errorf("%w: the task that starts it was told to run, but %s. %s", ErrIndeterminate, detail, checkFirst)
	}
	plan.Process = process
	recordLaunch()
	unlock()
	if options.BridgeReady == nil || plan.Mission == "" {
		return plan.Launched, nil
	}
	// Opening a mission enters the editor several times over its first
	// frames, and each entry makes the bridge reject the request that
	// follows a status. Ready means two answers in a row agree.
	started := clock.Now()
	last := errors.New("it never answered")
	var previous BridgeState
	for {
		state, err := options.BridgeReady(ctx, process)
		switch {
		case err != nil:
			last, previous = err, BridgeState{}
		case state == previous:
			plan.Bridge, plan.BridgeWaited = state, clock.Now().Sub(started)
			return plan.Launched, nil
		default:
			last, previous = errors.New("it answered, and the game was still entering the editor"), state
		}
		if clock.Now().Sub(started) >= options.BridgeWait {
			return plan.Launched, fmt.Errorf("%w within %s: %v. The game (pid %d) is still running; look at it at the desktop, or end it with `aarma stop --pid %d`", ErrNoBridge, options.BridgeWait, last, process.PID, process.PID)
		}
		if err := clock.Sleep(ctx, bridgePollInterval); err != nil {
			return plan.Launched, err
		}
	}
}

type launchPlan struct{ Launched }

func planLaunch(host Host, options LaunchOptions) (launchPlan, error) {
	plan := launchPlan{Launched{Play: options.Play}}
	var err error
	if plan.Executable, err = ResolveExecutable(host, options.GameDir); err != nil {
		return plan, err
	}
	bridge := options.BridgeMod
	if bridge == "" {
		self, err := host.Executable()
		if err != nil {
			return plan, fmt.Errorf("could not find aarma's own location to look for the bridge mod: %v. Pass --bridge-mod", err)
		}
		bridge = filepath.Join(filepath.Dir(self), "@aarma")
	}
	for i, mod := range append([]string{bridge}, options.Mods...) {
		what := "the mod"
		if i == 0 {
			what = "the bridge mod"
		}
		if mod, err = absolute(mod); err != nil {
			return plan, err
		}
		if !isDir(mod) {
			hint := ""
			if i == 0 {
				hint = ". The game would start without the bridge. Pass --bridge-mod or set AARMA_BRIDGE_MOD"
			}
			return plan, fmt.Errorf("%s directory %s is not there%s", what, mod, hint)
		}
		if err := checkPath(what, mod); err != nil {
			return plan, err
		}
		plan.Mods = append(plan.Mods, mod)
	}
	if !options.OwnProfile {
		profile := options.ProfileDir
		if profile == "" {
			local, err := host.LocalAppData()
			if err != nil {
				return plan, fmt.Errorf("could not find the local application data directory for the default profile: %v. Pass --profile-dir", err)
			}
			profile = gamelog.ProfilePath(local, false)
			if options.PlayProfile {
				profile = gamelog.PlayProfilePath(local)
			}
		}
		if plan.ProfileDir, err = absolute(profile); err != nil {
			return plan, err
		}
		if err := checkPath("the profile directory", plan.ProfileDir); err != nil {
			return plan, err
		}
	}
	if options.Mission != "" {
		mission, err := absolute(options.Mission)
		if err != nil {
			return plan, err
		}
		if isDir(mission) {
			mission = filepath.Join(mission, "mission.sqm")
		}
		if !strings.EqualFold(filepath.Base(mission), "mission.sqm") || !isFile(mission) {
			return plan, fmt.Errorf("%s is not a mission: give a mission folder or its mission.sqm", mission)
		}
		if err := checkPath("the mission", mission); err != nil {
			return plan, err
		}
		plan.Mission = mission
	}

	// -noPause keeps the mission running when the window is not in front.
	arguments := []string{"-noPause"}
	if !options.Play {
		// A window leaves the desktop usable while an agent drives the game.
		arguments = append(arguments, "-window")
	}
	arguments = append(arguments, "-noSplash")
	if plan.Mission != "" {
		// Only with a mission: without its background scene the main menu
		// runs nothing per frame, and the bridge would never answer there.
		arguments = append(arguments, "-skipIntro")
	}
	arguments = append(arguments, "-mod="+quoted(strings.Join(plan.Mods, ";")))
	if plan.ProfileDir != "" {
		arguments = append(arguments, "-profiles="+quoted(plan.ProfileDir))
	}
	if plan.Mission != "" {
		arguments = append(arguments, quoted(plan.Mission))
	}
	plan.Arguments = strings.Join(arguments, " ")
	return plan, nil
}

func desktopSession(ctx context.Context, host Host, userSID string) (Session, error) {
	session, err := host.DesktopSession(ctx)
	if err != nil {
		return session, fmt.Errorf("could not find out who is logged on at the desktop: %v. Nothing was started", err)
	}
	if !session.LoggedOn {
		return session, errors.New("nobody is logged on at this machine's desktop. The game needs a desktop session to draw in, and an ssh or service login has none. Log on at the machine itself, start Steam, and run launch again")
	}
	if session.UserSID != userSID {
		return session, fmt.Errorf("the desktop session belongs to another user (%s) and aarma is running as %s. The game can only be started in your own desktop session. Log on at the desktop as the user that runs aarma", session.UserSID, userSID)
	}
	return session, nil
}

// awaitGame waits for the process the task started to be listed as a game
// in the desktop session. A game that someone else started in the meantime
// is not the task's and is never returned.
func awaitGame(ctx context.Context, host Host, clock Clock, executable string, session, pid uint32, limit time.Duration, before []Process) (Process, bool, error) {
	for waited := time.Duration(0); ; waited += pollInterval {
		games, err := runningGames(ctx, host, executable)
		if err != nil {
			return Process{}, false, err
		}
		for _, game := range games {
			if game.Session == session && game.PID == pid && !slices.ContainsFunc(before, func(prior Process) bool {
				return prior.PID == game.PID && prior.CreatedTicks == game.CreatedTicks
			}) {
				return game, true, nil
			}
		}
		if waited >= limit {
			return Process{}, false, nil
		}
		if err := clock.Sleep(ctx, pollInterval); err != nil {
			return Process{}, false, err
		}
	}
}

func absolute(path string) (string, error) {
	full, err := filepath.Abs(path)
	if err != nil {
		return "", fmt.Errorf("could not make %q an absolute path: %v", path, err)
	}
	return full, nil
}

func isFile(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular()
}

func isDir(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}
