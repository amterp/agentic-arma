package workspace

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"

	"github.com/amterp/agentic-arma/internal/localstate"
)

const checkpointsDir = "checkpoints"

func (s Store) Checkpoint(ctx context.Context, name, checkpoint, expectedSHA256 string) (Checkpoint, error) {
	if !identifier.MatchString(checkpoint) {
		return Checkpoint{}, fmt.Errorf("invalid checkpoint name %q", checkpoint)
	}
	w, err := s.lock(name)
	if err != nil {
		return Checkpoint{}, err
	}
	defer w.Close()
	mission, err := checkedDir(w.root, w.missionDir())
	if err != nil {
		return Checkpoint{}, err
	}
	defer mission.Close()
	if err := requireMission(mission); err != nil {
		return Checkpoint{}, err
	}
	if err := w.root.MkdirAll(checkpointsDir, 0700); err != nil {
		return Checkpoint{}, err
	}
	target := filepath.Join(checkpointsDir, "cp-"+checkpoint)
	if err := missing(w.root, target); err != nil {
		return Checkpoint{}, err
	}
	stage := filepath.Join(checkpointsDir, ".stage-"+rand.Text())
	if err := w.root.Mkdir(stage, 0700); err != nil {
		return Checkpoint{}, err
	}
	defer w.root.RemoveAll(stage)
	digest, err := copyTo(ctx, mission, w.root, filepath.Join(stage, w.manifest.Folder))
	if err != nil {
		return Checkpoint{}, err
	}
	if expectedSHA256 != "" && digest != expectedSHA256 {
		return Checkpoint{}, fmt.Errorf("mission revision changed: expected %s, copied %s", expectedSHA256, digest)
	}
	record := checkpointRecord{formatVersion, digest}
	if err := localstate.WriteJSON(w.root, filepath.Join(stage, checkpointFile), record); err != nil {
		return Checkpoint{}, err
	}
	if err := ctx.Err(); err != nil {
		return Checkpoint{}, err
	}
	if err := w.root.Rename(stage, target); err != nil {
		return Checkpoint{}, err
	}
	return Checkpoint{
		Name: checkpoint, MissionPath: filepath.Join(w.root.Name(), target, w.manifest.Folder, missionFile),
		RevisionSHA256: digest, Source: "disk",
	}, nil
}

func (s Store) Checkpoints(ctx context.Context, name string) ([]Checkpoint, error) {
	result := []Checkpoint{}
	w, err := s.lock(name)
	if err != nil {
		return nil, err
	}
	defer w.Close()
	list, err := entries(w.root, checkpointsDir, "cp-")
	if errors.Is(err, fs.ErrNotExist) {
		return result, nil
	}
	if err != nil {
		return nil, err
	}
	for _, name := range list {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		checkpoint, err := w.checkpoint(name)
		if err != nil {
			return nil, err
		}
		result = append(result, checkpoint)
	}
	return result, nil
}

func (w *lockedWorkspace) checkpoint(name string) (Checkpoint, error) {
	target := filepath.Join(checkpointsDir, "cp-"+name)
	root, err := checkedDir(w.root, target)
	if err != nil {
		return Checkpoint{}, err
	}
	defer root.Close()
	var record checkpointRecord
	if err := localstate.ReadJSON(root, checkpointFile, stateMaxBytes, &record); err != nil {
		return Checkpoint{}, err
	}
	if record.Version != formatVersion || !validDigest(record.RevisionSHA256) {
		return Checkpoint{}, fmt.Errorf("invalid or unsupported checkpoint %q", name)
	}
	return Checkpoint{name, filepath.Join(root.Name(), w.manifest.Folder, missionFile), record.RevisionSHA256, "disk"}, nil
}

// Restore makes a new mission copy from a checkpoint, has the editor open
// it, and selects it. The copy it replaces is kept.
func (s Store) Restore(ctx context.Context, name, checkpoint string, open Open) (Mission, error) {
	if !identifier.MatchString(checkpoint) {
		return Mission{}, fmt.Errorf("invalid checkpoint name %q", checkpoint)
	}
	w, err := s.lock(name)
	if err != nil {
		return Mission{}, err
	}
	defer w.Close()
	saved, err := w.checkpoint(checkpoint)
	if err != nil {
		return Mission{}, err
	}
	return w.replace(ctx, s, filepath.Join(checkpointsDir, "cp-"+checkpoint, w.manifest.Folder), saved.RevisionSHA256, nil, open)
}

func (w *lockedWorkspace) activate(ctx context.Context, id, rel, expectedSHA256 string) error {
	dir, err := checkedDir(w.root, rel)
	if err != nil {
		return err
	}
	defer dir.Close()
	digest, err := visitContents(ctx, dir, nil)
	if err != nil {
		return err
	}
	if digest != expectedSHA256 {
		return errors.New("staged mission changed before activation")
	}
	if err := w.recordCopy(id, selectedCopy, ""); err != nil {
		return fmt.Errorf("record selected copy: %w", err)
	}
	record := w.manifest
	record.ActiveID = id
	return localstate.WriteJSON(w.root, manifestFile, record)
}
