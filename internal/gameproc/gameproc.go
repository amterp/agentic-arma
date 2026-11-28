// Package gameproc finds running Arma 3 processes. The pipe client and the
// commands that start and stop the game both use it, so they cannot disagree
// about which process is the game.
package gameproc

import (
	"errors"
	"fmt"
	"strings"
)

const ExecutableName = "arma3_x64.exe"

// Process identifies one running game. A pid alone can be reused, so the
// creation time and image path travel with it.
type Process struct {
	PID          uint32
	Session      uint32
	CreatedTicks uint64 // Windows FILETIME: 100 ns intervals since 1601
	Image        string
	OwnerSID     string
}

var ErrNoGame = errors.New("no Arma 3 process is running for this Windows user")

// OwnedBy keeps the processes one user runs. The game's directory is not
// compared, so a game started by hand or from Steam counts wherever it is installed.
func OwnedBy(processes []Process, ownerSID string) []Process {
	var owned []Process
	for _, process := range processes {
		if process.OwnerSID == ownerSID {
			owned = append(owned, process)
		}
	}
	return owned
}

// Only returns the single game of a user, for commands given no pid.
func Only(processes []Process, ownerSID string) (Process, error) {
	owned := OwnedBy(processes, ownerSID)
	switch len(owned) {
	case 0:
		return Process{}, ErrNoGame
	case 1:
		return owned[0], nil
	}
	var pids []string
	for _, process := range owned {
		pids = append(pids, fmt.Sprint(process.PID))
	}
	return Process{}, fmt.Errorf("multiple Arma 3 processes are running for this user (pids %s); select one with --pid", strings.Join(pids, ", "))
}
