package cli

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/amterp/agentic-arma/internal/game"
	"github.com/amterp/agentic-arma/internal/workspace"
)

type launchReservation struct {
	deps   Dependencies
	active workspace.ActiveMission
	named  bool
}

func (r launchReservation) reserve(requestedAt time.Time, task string, planned game.Launched, running []game.Process) (func() error, error) {
	if !r.named && len(running) != 0 {
		local, err := r.deps.appData()
		if err != nil {
			return nil, err
		}
		var managed []game.Process
		for _, process := range running {
			record, _, err := launchForProcess(local, process)
			if err != nil {
				return nil, err
			}
			if record != nil {
				managed = append(managed, process)
			}
		}
		if len(managed) != 0 {
			return nil, &game.AlreadyRunning{Processes: managed}
		}
	}
	var claim workspace.GameClaim
	var previous *launchRecord
	if r.active.MissionPath != "" {
		var err error
		if claim, err = r.active.GameClaim(); err != nil {
			return nil, err
		}
		if err := checkWorkspaceClaim(claim, r.active.GameClaimPath(), game.Process{}, running); err != nil {
			return nil, err
		}
		if r.named && len(running) != 0 {
			locked, err := r.deps.Files.orDefault().WriteLocked(r.active.MissionPath)
			if err != nil {
				return nil, fmt.Errorf("check the workspace mission file: %w", err)
			}
			if locked {
				return nil, fmt.Errorf("the workspace mission file is already held open: %s", r.active.MissionPath)
			}
		}
	}
	if r.named {
		dir := planned.ProfileDir
		if err := ordinaryProfilePath(dir); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return nil, err
		}
		var err error
		if previous, err = readLaunchFile(dir, parallelRecordFile); err != nil {
			return nil, err
		}
		if previous != nil {
			if previous.State == launchIndeterminate {
				return nil, fmt.Errorf("a previous start to %q is indeterminate (task %s, record %s). See `aarma guide recover`", dir, previous.Task,
					filepath.Join(dir, parallelRecordFile))
			}
			if slices.ContainsFunc(running, previous.matches) {
				return nil, fmt.Errorf("parallel profile %q is in use by pid %d", dir, previous.PID)
			}
		}
	}
	restoreWorkspace := func() error {
		if r.active.MissionPath != "" {
			return r.active.SetGameClaim(claim)
		}
		return nil
	}
	if r.active.MissionPath != "" {
		if err := r.active.SetGameClaim(workspace.GameClaim{Task: task}); err != nil {
			return nil, err
		}
	}
	if !r.named {
		return restoreWorkspace, nil
	}
	pending, err := launchDetails("", requestedAt, planned, r.active.Mission)
	if err == nil {
		pending.Task = task
		err = saveLaunchRecord(planned.ProfileDir, parallelRecordFile, pending)
	}
	if err != nil {
		return nil, errors.Join(err, restoreWorkspace())
	}
	return func() error {
		path := filepath.Join(planned.ProfileDir, parallelRecordFile)
		if previous == nil {
			err := os.Remove(path)
			if errors.Is(err, fs.ErrNotExist) {
				err = nil
			}
			return errors.Join(err, restoreWorkspace())
		}
		return errors.Join(saveLaunchRecord(planned.ProfileDir, parallelRecordFile, *previous), restoreWorkspace())
	}, nil
}

func (r launchReservation) record(requestedAt time.Time, launched game.Launched) error {
	var profileErr, claimErr error
	hasWorkspace := launched.Process.PID != 0 && r.active.MissionPath != ""
	if hasWorkspace {
		claimErr = r.active.SetGameClaim(processClaim(launched.Process))
	}
	claimed := hasWorkspace && claimErr == nil
	if !r.named {
		profileErr = recordLaunch(r.deps, requestedAt, launched, r.active.Mission, claimed)
	} else if launched.Process.PID != 0 {
		record, err := launchDetails("", requestedAt, launched, r.active.Mission)
		if err == nil {
			record.WorkspaceClaimed = claimed
			err = saveLaunchRecord(launched.ProfileDir, parallelRecordFile, record)
		}
		profileErr = err
	}
	return errors.Join(profileErr, claimErr)
}

func processClaim(process game.Process) workspace.GameClaim {
	return workspace.GameClaim{PID: process.PID, CreatedFiletime100ns: process.CreatedTicks}
}

func checkWorkspaceClaim(claim workspace.GameClaim, path string, target game.Process, running []game.Process) error {
	if claim.Task != "" {
		return fmt.Errorf("the workspace has a launch of unknown outcome (task %s, claim %s). See `aarma guide recover`", claim.Task, path)
	}
	if slices.ContainsFunc(running, func(process game.Process) bool {
		return claim == processClaim(process) && claim != processClaim(target)
	}) {
		return fmt.Errorf("the workspace is held by pid %d until that game exits", claim.PID)
	}
	return nil
}

type claimedWorkspace interface {
	GameClaim() (workspace.GameClaim, error)
	GameClaimPath() string
	SetGameClaim(workspace.GameClaim) error
}

func claimWorkspace(ctx context.Context, deps Dependencies, locked claimedWorkspace, pid uint32, opening string) (func() error, error) {
	previous, target, err := workspaceClaimForGame(ctx, deps, locked, pid, opening)
	if err != nil {
		return nil, err
	}
	claim := processClaim(target)
	if target.PID == 0 || previous == claim {
		return func() error { return nil }, nil
	}
	if err := locked.SetGameClaim(claim); err != nil {
		return nil, err
	}
	return func() error { return locked.SetGameClaim(previous) }, nil
}

func workspaceClaimForGame(ctx context.Context, deps Dependencies, locked claimedWorkspace, pid uint32, opening string) (workspace.GameClaim, game.Process, error) {
	previous, err := locked.GameClaim()
	if err != nil {
		return workspace.GameClaim{}, game.Process{}, err
	}
	running, err := ownedGames(ctx, deps.Game)
	if err != nil {
		return workspace.GameClaim{}, game.Process{}, err
	}
	target, _ := findGame(running, pid)
	if err := deps.selection.verify(target); err != nil {
		return workspace.GameClaim{}, game.Process{}, err
	}
	if err := checkWorkspaceClaim(previous, locked.GameClaimPath(), target, running); err != nil {
		return workspace.GameClaim{}, game.Process{}, err
	}
	if opening != "" && len(running) > 1 && previous != processClaim(target) {
		locked, err := deps.Files.orDefault().WriteLocked(opening)
		if err != nil {
			return workspace.GameClaim{}, game.Process{}, fmt.Errorf("check the workspace mission file: %w", err)
		}
		if locked {
			return workspace.GameClaim{}, game.Process{}, fmt.Errorf("the workspace mission file is already held open: %s", opening)
		}
	}
	return previous, target, nil
}

func allGamesClaimed(deps Dependencies, running []game.Process) bool {
	local, err := deps.appData()
	if err != nil || len(running) == 0 {
		return false
	}
	for _, process := range running {
		record, _, err := launchForProcess(local, process)
		if err != nil || record == nil || !record.WorkspaceClaimed {
			return false
		}
	}
	return true
}

func refuseParallelProfile(deps Dependencies, profile string) error {
	local, err := deps.appData()
	if err != nil {
		return nil
	}
	base, err := filepath.Abs(filepath.Join(local, name, parallelDir))
	if err != nil {
		return err
	}
	profile, err = filepath.Abs(profile)
	if err != nil {
		return err
	}
	if resolved, err := filepath.EvalSymlinks(profile); err == nil {
		profile = resolved
	}
	rel, err := filepath.Rel(base, profile)
	if err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return fmt.Errorf("profile directory %q is reserved for `aarma launch --parallel`", profile)
	}
	return nil
}
