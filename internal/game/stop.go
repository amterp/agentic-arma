package game

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

const closeTaskLimit = 10 * time.Second
const endWaitLimit = 10 * time.Second

type StopOptions struct {
	GameDir string
	PID     uint32 // 0: the only running game
	// CreatedTicks, when not 0, names one process for good: a later
	// process that reused the pid is not the game to stop.
	CreatedTicks uint64
	Wait         time.Duration
	Kill         bool // end the process without asking its window to close
	NoKill       bool // never end the process
	TaskID       string
}

type Stopped struct {
	Running  bool // false: there was no game to stop
	Process  Process
	Ended    bool // true: the process was ended; false: it closed when asked
	Took     time.Duration
	Warnings []string
}

// ErrSeveralGames carries the list in its message; the caller must pick one.
var ErrSeveralGames = errors.New("more than one game is running")

func Stop(ctx context.Context, host Host, clock Clock, options StopOptions) (Stopped, error) {
	executable, err := ResolveExecutable(host, options.GameDir)
	if err != nil {
		return Stopped{}, err
	}
	games, err := runningGames(ctx, host, executable)
	if err != nil {
		return Stopped{}, fmt.Errorf("could not list running games: %v. Nothing was stopped", err)
	}
	if options.CreatedTicks != 0 {
		games = slices.DeleteFunc(games, func(game Process) bool {
			return game.PID != options.PID || game.CreatedTicks != options.CreatedTicks
		})
		if len(games) == 0 {
			return Stopped{}, nil
		}
	}
	game, found, err := pick(games, options.PID, executable)
	if err != nil || !found {
		return Stopped{}, err
	}
	handle, err := host.Open(game)
	if err != nil {
		return Stopped{}, fmt.Errorf("could not open the game's process (pid %d): %v. Nothing was stopped", game.PID, err)
	}
	defer handle.Close()

	result := Stopped{Running: true, Process: game}
	started := clock.Now()
	if !options.Kill {
		if err := requestClose(ctx, host, game, options.TaskID, &result); err != nil {
			return result, err
		}
		exited, err := handle.Wait(ctx, options.Wait)
		if err != nil {
			return result, fmt.Errorf("waiting for the game (pid %d) to exit failed: %v. It was asked to close and may still be running", game.PID, err)
		}
		if exited {
			result.Took = clock.Now().Sub(started)
			return result, nil
		}
		if options.NoKill {
			return result, fmt.Errorf("the game (pid %d) was asked to close and is still running after %s. It may be showing a dialog. Nothing was ended because of --no-kill", game.PID, options.Wait)
		}
	}
	if err := handle.End(); err != nil {
		return result, fmt.Errorf("could not end the game's process (pid %d): %v. It is still running", game.PID, err)
	}
	exited, err := handle.Wait(ctx, endWaitLimit)
	if err != nil || !exited {
		return result, fmt.Errorf("the game's process (pid %d) was told to end and has not exited after %s (%v). Check it at the desktop", game.PID, endWaitLimit, err)
	}
	result.Ended = true
	result.Took = clock.Now().Sub(started)
	return result, nil
}

func pick(games []Process, pid uint32, executable string) (Process, bool, error) {
	if pid != 0 {
		for _, game := range games {
			if game.PID == pid {
				return game, true, nil
			}
		}
		return Process{}, false, fmt.Errorf("pid %d is not a game this command may stop: it must be %s running as the current user. Nothing was stopped", pid, executable)
	}
	switch len(games) {
	case 0:
		return Process{}, false, nil
	case 1:
		return games[0], true, nil
	}
	var list []string
	for _, game := range games {
		list = append(list, fmt.Sprintf("pid %d (session %d)", game.PID, game.Session))
	}
	return Process{}, false, fmt.Errorf("%w: %s. Name one with --pid", ErrSeveralGames, strings.Join(list, ", "))
}

// requestClose runs this program's close-window command in the game's own
// session, because only a process there can reach the game's window. It
// returns an error unless a close request was actually posted: ending a game
// that was never asked could discard unsaved work, and that is the user's call.
func requestClose(ctx context.Context, host Host, game Process, taskID string, result *Stopped) error {
	cannot := func(why string) error {
		return fmt.Errorf("the game (pid %d) could not be asked to close: %s. It is still running. To end it without asking, which discards unsaved work, run the same command again with --kill", game.PID, why)
	}
	userSID, err := host.UserSID()
	if err != nil {
		return cannot(fmt.Sprintf("the current user's identity could not be read (%v)", err))
	}
	session, err := host.DesktopSession(ctx)
	if err != nil {
		return cannot(fmt.Sprintf("the desktop session could not be queried (%v)", err))
	}
	if !session.LoggedOn || session.UserSID != userSID || session.ID != game.Session {
		return cannot(fmt.Sprintf("it runs in session %d, which is not a desktop session this user is logged on to", game.Session))
	}
	self, err := host.Executable()
	if err != nil {
		return cannot(fmt.Sprintf("aarma's own location could not be found (%v)", err))
	}
	if err := checkPath("aarma's own path", self); err != nil {
		return cannot(err.Error())
	}
	arguments := fmt.Sprintf("close-window --pid %d --created %d --image %s", game.PID, game.CreatedTicks, quoted(game.Image))
	name := "aarma-close-" + taskID
	task, err := host.RunTask(ctx, name, taskDefinition(userSID, self, arguments, filepath.Dir(self)), session.ID)
	if err != nil {
		return cannot(fmt.Sprintf("the scheduled task %q could not be registered and run (%v)", name, err))
	}
	code, finished, exitErr := task.ExitCode(ctx, closeTaskLimit)
	if err := task.Delete(); err != nil {
		result.Warnings = append(result.Warnings, fmt.Sprintf("The scheduled task %q could not be deleted: %v. It has no trigger and will not run again on its own. Remove it with: schtasks /Delete /TN %s /F", name, err, name))
	}
	switch {
	case exitErr != nil:
		return cannot(fmt.Sprintf("the close request's result could not be read (%v)", exitErr))
	case !finished:
		return cannot(fmt.Sprintf("the close request did not finish within %s", closeTaskLimit))
	case code == ClosePosted:
		return nil
	case code == CloseNoWindow:
		return cannot("it has no window yet, or none that is visible")
	case code == CloseRefused:
		return cannot("Windows refused the close request")
	case code == CloseWrongProcess:
		return cannot("its pid no longer names the same process")
	}
	return cannot(fmt.Sprintf("the close request ended with unexpected code %d", code))
}
