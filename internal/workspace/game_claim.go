package workspace

import (
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"

	"github.com/amterp/agentic-arma/internal/localstate"
)

const gameClaimFile = "game-claim.json"

type GameClaim struct {
	PID                  uint32 `json:"pid,omitempty"`
	CreatedFiletime100ns uint64 `json:"created_filetime_100ns,string,omitempty"`
	Task                 string `json:"task,omitempty"`
}

func (m ActiveMission) GameClaim() (GameClaim, error) { return m.workspace.gameClaim() }

func (m ActiveMission) SetGameClaim(claim GameClaim) error {
	return m.workspace.setGameClaim(claim)
}

func (m ActiveMission) GameClaimPath() string { return m.workspace.gameClaimPath() }

func (w *lockedWorkspace) gameClaimPath() string {
	return filepath.Join(w.root.Name(), gameClaimFile)
}

func (w *lockedWorkspace) gameClaim() (GameClaim, error) {
	var record struct {
		Version int `json:"version"`
		GameClaim
	}
	err := localstate.ReadJSON(w.root, gameClaimFile, stateMaxBytes, &record)
	if errors.Is(err, fs.ErrNotExist) {
		return GameClaim{}, nil
	}
	if err != nil {
		return GameClaim{}, fmt.Errorf("read workspace game claim: %w", err)
	}
	if record.Version != formatVersion || !record.GameClaim.valid() {
		return GameClaim{}, errors.New("invalid or unsupported workspace game claim")
	}
	return record.GameClaim, nil
}

func (w *lockedWorkspace) setGameClaim(claim GameClaim) error {
	if claim == (GameClaim{}) {
		err := w.root.Remove(gameClaimFile)
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return err
	}
	if !claim.valid() {
		return errors.New("invalid workspace game claim")
	}
	return localstate.WriteJSON(w.root, gameClaimFile, struct {
		Version int `json:"version"`
		GameClaim
	}{formatVersion, claim})
}

func (claim GameClaim) valid() bool {
	if claim.Task != "" {
		return claim.PID == 0 && claim.CreatedFiletime100ns == 0
	}
	return claim.PID != 0 && claim.CreatedFiletime100ns != 0
}
