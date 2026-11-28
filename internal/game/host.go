// Package game starts and stops the game on the machine it is installed on.
// Everything that touches the machine goes through Host, so the decisions
// here run and are tested on any system.
package game

import (
	"context"
	"errors"
	"os"
	"strings"
	"time"
)

const ExecutableName = "arma3_x64.exe"

// ErrNotSameProcess means a pid no longer names the process that was listed:
// its image, owner or creation time differs.
var ErrNotSameProcess = errors.New("the process is not the one that was listed")

// ErrTaskExists means a scheduled task of the requested name is already registered.
var ErrTaskExists = errors.New("a scheduled task of that name already exists")

// Session describes who is logged on at the machine's physical desktop.
type Session struct {
	ID           uint32
	LoggedOn     bool
	UserSID      string
	SteamRunning bool
}

// Process identifies one running game. A pid alone can be reused, so the
// creation time and image path travel with it.
type Process struct {
	PID          uint32
	Session      uint32
	CreatedTicks uint64 // Windows FILETIME: 100 ns intervals since 1601
	Image        string
	OwnerSID     string
}

// Handle holds one process open, so that checking, waiting and ending all
// act on the same process whatever happens to its pid.
type Handle interface {
	Wait(ctx context.Context, limit time.Duration) (exited bool, err error)
	End() error
	Close()
}

type TaskRun interface {
	// ExitCode waits up to limit for the task's action to finish.
	ExitCode(ctx context.Context, limit time.Duration) (code uint32, finished bool, err error)
	Delete() error
}

// Close results, which are also the exit codes of the close-window command.
const (
	ClosePosted       = 0
	CloseNoWindow     = 3
	CloseRefused      = 4
	CloseWrongProcess = 5
)

type Host interface {
	// Lock keeps two launches by the same user from both passing the
	// "no game is running" check.
	Lock(ctx context.Context) (unlock func(), err error)
	UserSID() (string, error)
	DesktopSession(ctx context.Context) (Session, error)
	// Processes lists the running processes whose executable has this file
	// name, leaving out any it cannot read the image or owner of.
	Processes(ctx context.Context, executableName string) ([]Process, error)
	// Open fails with ErrNotSameProcess unless the pid still names that process.
	Open(process Process) (Handle, error)
	// RunTask registers a new task from its XML definition and runs it once
	// in the given session. It fails with ErrTaskExists rather than replace one.
	RunTask(ctx context.Context, name, definition string, session uint32) (TaskRun, error)
	GameDir() (string, error)
	Executable() (string, error)
	LocalAppData() (string, error)
	// CloseMainWindow posts one close request to the process's main window
	// and returns one of the Close results.
	CloseMainWindow(process Process) int
}

type Clock struct {
	Sleep func(ctx context.Context, d time.Duration) error
	Now   func() time.Time
}

// runningGames lists the processes that are the game: the image is the same
// file as the executable, and the owner is the current user. A program of
// the same name elsewhere, or another user's game, is not it.
func runningGames(ctx context.Context, host Host, executable string) ([]Process, error) {
	userSID, err := host.UserSID()
	if err != nil {
		return nil, err
	}
	candidates, err := host.Processes(ctx, ExecutableName)
	if err != nil {
		return nil, err
	}
	var games []Process
	for _, candidate := range candidates {
		if candidate.OwnerSID == userSID && sameFile(candidate.Image, executable) {
			games = append(games, candidate)
		}
	}
	return games, nil
}

// sameFile asks the filesystem, because comparing names would have to guess
// whether each directory on the path is case-sensitive.
func sameFile(a, b string) bool {
	first, err := os.Stat(a)
	if err != nil {
		return false
	}
	second, err := os.Stat(b)
	return err == nil && os.SameFile(first, second)
}

// IsGameImage reports whether a path's file name is the game executable's.
// It accepts either separator so the answer is the same on any system.
func IsGameImage(image string) bool {
	name := image[strings.LastIndexAny(image, `\/`)+1:]
	return strings.EqualFold(name, ExecutableName)
}
