package workspace

import (
	"errors"
	"io/fs"
	"path/filepath"

	"github.com/amterp/agentic-arma/internal/localstate"
)

const (
	historyDir   = "copy-history"
	stagedCopy   = "staged"
	selectedCopy = "selected"
	syncedCopy   = "superseded_by_sync"
	restoredCopy = "abandoned_by_restore"
)

type copyHistory struct {
	Version        int    `json:"version"`
	State          string `json:"state"`
	RevisionSHA256 string `json:"revision_sha256,omitempty"`
}

func (w *lockedWorkspace) recordCopy(id, state, revisionSHA256 string) error {
	if err := w.root.Mkdir(historyDir, 0700); err != nil && !errors.Is(err, fs.ErrExist) {
		return err
	}
	dir, err := checkedDir(w.root, historyDir)
	if err != nil {
		return err
	}
	defer dir.Close()
	return localstate.WriteJSON(dir, id+".json", copyHistory{formatVersion, state, revisionSHA256})
}

func (w *lockedWorkspace) copyHistory(id string) copyHistory {
	dir, err := checkedDir(w.root, historyDir)
	if err != nil {
		return copyHistory{}
	}
	defer dir.Close()
	var record copyHistory
	if err := localstate.ReadJSON(dir, id+".json", stateMaxBytes, &record); err != nil || record.Version != formatVersion {
		return copyHistory{}
	}
	return record
}

func (w *lockedWorkspace) forgetCopy(id string) {
	dir, err := checkedDir(w.root, historyDir)
	if err == nil {
		defer dir.Close()
		_ = dir.Remove(id + ".json")
	}
	w.forgetRevisions(id)
}

func discardedCopyPath(id string) string {
	return filepath.Join("copies", ".prune-copy-"+id)
}
