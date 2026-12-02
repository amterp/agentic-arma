package workspace

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// Candidate is a staged mission copy that the editor is asked to open
// before the workspace selects it.
type Candidate struct {
	Mission
	// Copies are the mission files of every copy the workspace holds, the
	// candidate's included, so a caller can tell whether the editor has
	// one of this workspace's missions open.
	Copies []string
	// SourceUnchanged fails if the files the candidate was staged from no
	// longer digest as they did then. Called after reading the editor's
	// state, it catches a save the editor made while the copy was staged.
	SourceUnchanged func(context.Context) error
	workspace       *lockedWorkspace
}

func (c Candidate) GameClaim() (GameClaim, error) { return c.workspace.gameClaim() }

func (c Candidate) SetGameClaim(claim GameClaim) error { return c.workspace.setGameClaim(claim) }

func (c Candidate) GameClaimPath() string { return c.workspace.gameClaimPath() }

// Open has the editor open a candidate and returns nil once it holds it,
// or once it is known that no editor has this workspace open.
type Open func(context.Context, Candidate) error

// NotOpened wraps a failure of Open that left every editor as it was, so
// the candidate can be discarded.
type NotOpened struct{ Err error }

func (e *NotOpened) Error() string { return e.Err.Error() }
func (e *NotOpened) Unwrap() error { return e.Err }

// NotSelected means the editor holds the candidate and the workspace still
// selects the copy before it. Both copies are kept.
type NotSelected struct {
	Candidate, Selected string
	Err                 error
}

func (e *NotSelected) Error() string {
	return fmt.Sprintf("the editor opened %q, and the workspace still selects %q: %v", e.Candidate, e.Selected, e.Err)
}
func (e *NotSelected) Unwrap() error { return e.Err }

// Sync makes a new mission copy holding the active copy's files with a
// batch of script, sound and conversation files installed over them, has the editor open it, and
// selects it. The game keeps every mission file it has read locked until it
// exits, so the copy the editor holds can never be changed in place.
func (s Store) Sync(ctx context.Context, name, sourcePath string, requested []string, open Open) (Mission, error) {
	w, err := s.lock(name)
	if err != nil {
		return Mission{}, err
	}
	defer w.Close()
	sourcePath, err = canonicalPath(sourcePath)
	if err != nil {
		return Mission{}, err
	}
	workspacePath, err := canonicalPath(w.root.Name())
	if err != nil {
		return Mission{}, err
	}
	if isWithin(sourcePath, workspacePath) || isWithin(workspacePath, sourcePath) {
		return Mission{}, errors.New("source directory and workspace overlap")
	}
	source, err := os.OpenRoot(sourcePath)
	if err != nil {
		return Mission{}, err
	}
	defer source.Close()
	scripts, err := stagedPaths(ctx, source, requested)
	if err != nil {
		return Mission{}, err
	}
	return w.replace(ctx, s, w.missionDir(), "", func(staged *os.Root) error {
		for _, script := range scripts {
			if err := copyScript(ctx, source, staged, script); err != nil {
				return fmt.Errorf("stage %q: %w", script, err)
			}
		}
		return nil
	}, open)
}

// CopyActive gives Eden a fresh copy of the selected files when it cannot
// save to the one it opened at launch. It uses the caller's workspace lock.
func (s Store) CopyActive(ctx context.Context, active ActiveMission, open Open) (ActiveMission, error) {
	w := active.workspace
	copy, err := w.replace(ctx, s, w.missionDir(), active.RevisionSHA256, nil, open)
	return ActiveMission{Mission: copy, workspace: w}, err
}

// replace stages a copy of the mission in sourceDir, applies change to it,
// has the editor open it and then selects it. An unchanged sync leaves
// the selected copy in place.
func (w *lockedWorkspace) replace(ctx context.Context, s Store, sourceDir, expectedSHA256 string,
	change func(*os.Root) error, open Open) (Mission, error) {
	if open == nil {
		return Mission{}, errors.New("a new mission copy needs a way to ask the editor to open it")
	}
	source, err := checkedDir(w.root, sourceDir)
	if err != nil {
		return Mission{}, err
	}
	defer source.Close()
	if err := requireMission(source); err != nil {
		return Mission{}, err
	}
	id, err := s.nextID()
	if err != nil {
		return Mission{}, err
	}
	if err := missing(w.root, discardedCopyPath(id)); err != nil {
		return Mission{}, err
	}
	if err := w.root.Mkdir(copyPath(id), 0700); err != nil {
		return Mission{}, err
	}
	discard := func() {
		if w.root.RemoveAll(copyPath(id)) == nil {
			w.forgetCopy(id)
		}
	}
	rel := filepath.Join(copyPath(id), w.manifest.Folder)
	copied, err := copyTo(ctx, source, w.root, rel)
	if err != nil {
		discard()
		return Mission{}, err
	}
	if expectedSHA256 != "" && copied != expectedSHA256 {
		discard()
		return Mission{}, errors.New("the files to copy have changed since their digest was recorded")
	}
	staged, err := checkedDir(w.root, rel)
	if err != nil {
		discard()
		return Mission{}, err
	}
	digest := copied
	if change != nil {
		if err = change(staged); err == nil {
			digest, err = visitContents(ctx, staged, nil)
		}
	}
	staged.Close()
	if err != nil {
		discard()
		return Mission{}, err
	}
	active := Mission{w.name, filepath.Join(w.root.Name(), w.missionDir(), missionFile), copied}
	if change != nil && sourceDir == w.missionDir() && digest == copied {
		discard()
		return active, nil
	}
	candidate := Mission{w.name, filepath.Join(w.root.Name(), rel, missionFile), digest}
	copies, err := w.copies()
	if err != nil {
		discard()
		return Mission{}, err
	}
	if err := w.recordCopy(id, stagedCopy, digest); err != nil {
		discard()
		return Mission{}, fmt.Errorf("record staged copy: %w", err)
	}
	sourceUnchanged := func(ctx context.Context) error {
		now, err := visitContents(ctx, source, nil)
		if err == nil && now != copied {
			err = errors.New("the mission changed on disk while its new copy was being made, as it does when Eden saves. Run the command again")
		}
		return err
	}
	if err := open(ctx, Candidate{candidate, copies, sourceUnchanged, w}); err != nil {
		var untouched *NotOpened
		if errors.As(err, &untouched) {
			discard()
			return Mission{}, err
		}
		return candidate, err
	}
	if err := w.activate(ctx, id, rel, digest); err != nil {
		return candidate, &NotSelected{candidate.MissionPath, active.MissionPath, err}
	}
	// A failed history write leaves the old copy protected by prune.
	if change != nil {
		_ = w.recordCopy(w.manifest.ActiveID, syncedCopy, copied)
	} else if sourceDir != w.missionDir() {
		_ = w.recordCopy(w.manifest.ActiveID, restoredCopy, "")
	}
	w.manifest.ActiveID = id
	return candidate, nil
}

func (w *lockedWorkspace) copies() ([]string, error) {
	entries, err := entries(w.root, "copies", "")
	if err != nil {
		return nil, err
	}
	var missions []string
	for _, entry := range entries {
		missions = append(missions, filepath.Join(w.root.Name(), "copies", entry, w.manifest.Folder, missionFile))
	}
	return missions, nil
}
