package workspace

import (
	"context"
	"crypto/rand"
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
			if err := w.root.Rename(backup, ".sync-recovered-"+rand.Text()); err != nil {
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

	mission, stage, _ := w.syncPaths()
	previous, revision, err := w.stageSync(ctx, source, paths, mission, stage)
	if err != nil {
		_ = w.root.RemoveAll(stage)
		return Mission{}, err
	}
	defer w.root.RemoveAll(stage)
	updated := Mission{w.name, filepath.Join(workspacePath, mission, missionFile), revision}
	if previous == revision {
		return updated, nil
	}
	if err := w.publishSync(ctx, previous); err != nil {
		return Mission{}, err
	}
	return updated, nil
}

func (w *lockedWorkspace) publishSync(ctx context.Context, previousSHA256 string) error {
	mission, stage, backup := w.syncPaths()
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := w.root.Rename(mission, backup); err != nil {
		return fmt.Errorf("retain previous mission before sync: %w", err)
	}
	err := w.verifyPreviousMission(ctx, backup, previousSHA256)
	if err == nil {
		err = w.root.Rename(stage, mission)
	}
	if err != nil {
		if recoverErr := w.recoverSync(); recoverErr != nil {
			return fmt.Errorf("publish sync: %w; could not restore previous mission: %v", err, recoverErr)
		}
		return fmt.Errorf("publish sync: %w", err)
	}
	// A later operation can preserve the backup if Windows still has it open.
	_ = w.root.RemoveAll(backup)
	return nil
}

func (w *lockedWorkspace) verifyPreviousMission(ctx context.Context, backup, expectedSHA256 string) error {
	previous, err := checkedDir(w.root, backup)
	if err != nil {
		return err
	}
	defer previous.Close()
	digest, err := visitContents(ctx, previous, nil)
	if err != nil {
		return err
	}
	if digest != expectedSHA256 {
		return errors.New("active mission changed while staging sync")
	}
	return nil
}

func (w *lockedWorkspace) stageSync(ctx context.Context, source *os.Root, scripts []string, mission, stage string) (string, string, error) {
	active, err := checkedDir(w.root, mission)
	if err != nil {
		return "", "", err
	}
	defer active.Close()
	if err := requireMission(active); err != nil {
		return "", "", err
	}
	if len(scripts) == 0 {
		digest, err := visitContents(ctx, active, nil)
		return digest, digest, err
	}
	before, err := copyTo(ctx, active, w.root, stage)
	if err != nil {
		return "", "", err
	}
	staged, err := checkedDir(w.root, stage)
	if err != nil {
		return "", "", err
	}
	defer staged.Close()
	for _, script := range scripts {
		if err := copyScript(ctx, source, staged, script); err != nil {
			return "", "", fmt.Errorf("stage %q: %w", script, err)
		}
	}
	after, err := visitContents(ctx, staged, nil)
	if err != nil {
		return "", "", err
	}
	return before, after, nil
}
