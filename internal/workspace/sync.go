package workspace

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
)

func (w *lockedWorkspace) syncPaths() (mission, stage, backup string) {
	mission = w.missionDir()
	return mission, ".sync-new", ".sync-old"
}

func (w *lockedWorkspace) recoverSync() error {
	mission, stage, backup := w.syncPaths()
	previous, err := w.root.Lstat(backup)
	if err == nil {
		if !previous.IsDir() {
			return fmt.Errorf("%q must be an ordinary directory", backup)
		}
		active, err := w.root.Lstat(mission)
		switch {
		case errors.Is(err, fs.ErrNotExist):
			if err := w.root.Rename(backup, mission); err != nil {
				return err
			}
		case err != nil:
			return err
		case !active.IsDir():
			return fmt.Errorf("%q must be an ordinary directory", mission)
		default:
			if err := w.root.RemoveAll(backup); err != nil {
				return err
			}
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return w.root.RemoveAll(stage)
}

func (s Store) Sync(ctx context.Context, name, sourcePath string, requested []string) (Mission, error) {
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
		return Mission{}, errors.New("script source and workspace overlap")
	}
	source, err := os.OpenRoot(sourcePath)
	if err != nil {
		return Mission{}, err
	}
	defer source.Close()
	paths, err := scriptPaths(ctx, source, requested)
	if err != nil {
		return Mission{}, err
	}

	mission, stage, backup := w.syncPaths()
	revision, changed, err := w.stageSync(ctx, source, paths, mission, stage)
	if err != nil {
		_ = w.root.RemoveAll(stage)
		return Mission{}, err
	}
	defer w.root.RemoveAll(stage)
	updated := Mission{w.name, filepath.Join(workspacePath, mission, missionFile), revision}
	if !changed {
		return updated, nil
	}
	if err := ctx.Err(); err != nil {
		return Mission{}, err
	}
	if err := w.root.Rename(mission, backup); err != nil {
		return Mission{}, fmt.Errorf("retain previous mission before sync: %w", err)
	}
	if err := w.root.Rename(stage, mission); err != nil {
		if recoverErr := w.recoverSync(); recoverErr != nil {
			return Mission{}, fmt.Errorf("publish sync: %w; could not restore previous mission: %v", err, recoverErr)
		}
		return Mission{}, fmt.Errorf("publish sync: %w", err)
	}
	// A later operation can remove the backup if Windows still has it open.
	_ = w.root.RemoveAll(backup)
	return updated, nil
}

func (w *lockedWorkspace) stageSync(ctx context.Context, source *os.Root, scripts []string, mission, stage string) (string, bool, error) {
	active, err := checkedDir(w.root, mission)
	if err != nil {
		return "", false, err
	}
	defer active.Close()
	if err := requireMission(active); err != nil {
		return "", false, err
	}
	if len(scripts) == 0 {
		digest, err := visitContents(ctx, active, nil)
		return digest, false, err
	}
	before, err := copyTo(ctx, active, w.root, stage)
	if err != nil {
		return "", false, err
	}
	staged, err := checkedDir(w.root, stage)
	if err != nil {
		return "", false, err
	}
	defer staged.Close()
	for _, script := range scripts {
		if err := copyScript(ctx, source, staged, script); err != nil {
			return "", false, fmt.Errorf("stage %q: %w", script, err)
		}
	}
	after, err := visitContents(ctx, staged, nil)
	if err != nil {
		return "", false, err
	}
	current, err := visitContents(ctx, active, nil)
	if err != nil {
		return "", false, err
	}
	if before != current {
		return "", false, errors.New("active mission changed while staging sync")
	}
	return after, before != after, nil
}
