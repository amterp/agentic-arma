package cli

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"github.com/amterp/agentic-arma/internal/game"
	"github.com/amterp/agentic-arma/internal/gamelog"
	"github.com/amterp/agentic-arma/internal/localstate"
	"github.com/amterp/agentic-arma/internal/workspace"
)

const (
	launchRecordFile     = "last-launch.json"
	launchRecordMaxBytes = 64 * 1024
	launchRecordVersion  = 1
	launchIndeterminate  = "indeterminate"
	launchStarted        = "started"
)

type launchRecord struct {
	Version              int       `json:"version"`
	State                string    `json:"state"`
	RequestedAt          time.Time `json:"requested_at"`
	PID                  uint32    `json:"pid,omitempty"`
	CreatedFiletime100ns uint64    `json:"created_filetime_100ns,string,omitempty"`
	ReportDir            string    `json:"report_dir"`
	Mission              string    `json:"mission,omitempty"`
	Workspace            string    `json:"workspace,omitempty"`
	RevisionSHA256       string    `json:"revision_sha256,omitempty"`
	// ManagedProfile marks a game launched with a profile directory aarma
	// chose. Only such a profile's folders are ever added to; a record
	// without the mark, as older ones are, does not allow it.
	ManagedProfile bool `json:"managed_profile,omitempty"`
	// Play marks a launch for a person to play. On the player's own
	// profile it is the one case that allows a link in its missions folder.
	Play bool `json:"play,omitempty"`
}

func recordLaunch(deps Dependencies, requestedAt time.Time, started game.Launched, selected workspace.Mission) error {
	reportDir := started.ProfileDir
	local, err := deps.appData()
	if err != nil {
		return fmt.Errorf("locate Local AppData: %w. Use log with --own-profile or --profile-dir", err)
	}
	if reportDir == "" {
		reportDir = gamelog.ProfilePath(local, true)
	}
	reportDir, err = filepath.Abs(reportDir)
	if err != nil {
		return err
	}
	record := launchRecord{
		Version: launchRecordVersion, State: launchIndeterminate, RequestedAt: requestedAt.UTC(),
		ReportDir: reportDir, Mission: started.Mission,
		Workspace: selected.Workspace, RevisionSHA256: selected.RevisionSHA256,
		ManagedProfile: started.ProfileDir != "", Play: started.Play,
	}
	if started.Process.PID != 0 {
		record.State, record.PID, record.CreatedFiletime100ns = launchStarted, started.Process.PID, started.Process.CreatedTicks
	}
	if err := saveLaunchRecord(filepath.Join(local, name), record); err != nil {
		return fmt.Errorf("%s start: %w. Use log --profile-dir %q", record.State, err, reportDir)
	}
	return nil
}

func saveLaunchRecord(dir string, record launchRecord) error {
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	return localstate.WriteJSON(root, launchRecordFile, record)
}

func readLaunchRecord(local string) (*launchRecord, error) {
	root, err := os.OpenRoot(filepath.Join(local, name))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer root.Close()
	var record launchRecord
	err = localstate.ReadJSON(root, launchRecordFile, launchRecordMaxBytes, &record)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	validState := record.State == launchStarted && record.PID != 0 ||
		record.State == launchIndeterminate && record.PID == 0 && record.CreatedFiletime100ns == 0
	if record.Version != launchRecordVersion || !validState || record.RequestedAt.IsZero() ||
		!filepath.IsAbs(record.ReportDir) || (record.Mission != "" && !filepath.IsAbs(record.Mission)) {
		return nil, errors.New("invalid or unsupported last launch record")
	}
	return &record, nil
}
