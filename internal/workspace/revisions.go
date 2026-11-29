package workspace

import (
	"errors"
	"io/fs"
	"time"

	"github.com/amterp/agentic-arma/internal/localstate"
)

const (
	revisionsDir      = "copy-revisions"
	maxNotedRevisions = 16
)

// notedRevision says a copy's files had a digest at a moment a command read
// them.
type notedRevision struct {
	AtUnixMS int64  `json:"at_unix_ms"`
	SHA256   string `json:"sha256"`
}

type copyRevisions struct {
	Version int             `json:"version"`
	Noted   []notedRevision `json:"noted"`
}

// NoteRevision records that the selected copy's files had this digest at
// this moment. A file's modification time cannot tell an edit from the
// editor saving the same scene again; a digest from before a moment can.
func (m ActiveMission) NoteRevision(sha256 string, at time.Time) error {
	w, id := m.workspace, m.workspace.manifest.ActiveID
	if err := w.root.Mkdir(revisionsDir, 0700); err != nil && !errors.Is(err, fs.ErrExist) {
		return err
	}
	dir, err := checkedDir(w.root, revisionsDir)
	if err != nil {
		return err
	}
	defer dir.Close()
	noted := w.notedRevisions(id)
	// The earliest moment the copy held these contents is the one kept, so
	// a later reading of the same contents does not move it past a
	// playthrough that began in between.
	if len(noted) > 0 && noted[len(noted)-1].SHA256 == sha256 {
		return nil
	}
	noted = append(noted, notedRevision{AtUnixMS: at.UnixMilli(), SHA256: sha256})
	if len(noted) > maxNotedRevisions {
		noted = noted[len(noted)-maxNotedRevisions:]
	}
	return localstate.WriteJSON(dir, id+".json", copyRevisions{formatVersion, noted})
}

func (w *lockedWorkspace) notedRevisions(id string) []notedRevision {
	dir, err := checkedDir(w.root, revisionsDir)
	if err != nil {
		return nil
	}
	defer dir.Close()
	var record copyRevisions
	if err := localstate.ReadJSON(dir, id+".json", stateMaxBytes, &record); err != nil || record.Version != formatVersion {
		return nil
	}
	return record.Noted
}

// revisionAt returns the digest noted last at or before a moment, or "".
func (w *lockedWorkspace) revisionAt(id string, at time.Time) string {
	noted := w.notedRevisions(id)
	for i := len(noted) - 1; i >= 0; i-- {
		if noted[i].AtUnixMS <= at.UnixMilli() {
			return noted[i].SHA256
		}
	}
	return ""
}

func (w *lockedWorkspace) forgetRevisions(id string) {
	dir, err := checkedDir(w.root, revisionsDir)
	if err == nil {
		defer dir.Close()
		_ = dir.Remove(id + ".json")
	}
}
