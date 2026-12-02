package cli

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/amterp/agentic-arma/internal/game"
	"github.com/amterp/agentic-arma/internal/gamelog"
	"github.com/amterp/agentic-arma/internal/localstate"
	"github.com/amterp/agentic-arma/internal/workspace"
)

const (
	launchRecordFile      = "last-launch.json"
	launchRecordMaxBytes  = 64 * 1024
	launchRecordVersion   = 1
	launchIndeterminate   = "indeterminate"
	launchStarted         = "started"
	parallelDir           = "parallel"
	parallelProfilePrefix = "profile-"
	parallelRecordFile    = "launch.json"
)

var parallelProfileName = regexp.MustCompile(`^[a-z0-9]([a-z0-9_-]{0,62}[a-z0-9])?$`)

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
	Play             bool   `json:"play,omitempty"`
	Task             string `json:"task,omitempty"`
	WorkspaceClaimed bool   `json:"workspace_claimed,omitempty"`
}

func launchDetails(local string, requestedAt time.Time, started game.Launched, selected workspace.Mission) (launchRecord, error) {
	reportDir := started.ProfileDir
	if reportDir == "" {
		reportDir = gamelog.ProfilePath(local, true)
	}
	reportDir, err := filepath.Abs(reportDir)
	if err != nil {
		return launchRecord{}, err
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
	return record, nil
}

func recordLaunch(deps Dependencies, requestedAt time.Time, started game.Launched, selected workspace.Mission, claimed bool) error {
	local, err := deps.appData()
	if err != nil {
		return fmt.Errorf("locate Local AppData: %w. Use log with --own-profile or --profile-dir", err)
	}
	record, err := launchDetails(local, requestedAt, started, selected)
	if err != nil {
		return err
	}
	record.WorkspaceClaimed = claimed
	if err := saveLaunchRecord(filepath.Join(local, name), launchRecordFile, record); err != nil {
		return fmt.Errorf("%s start: %w. Use log --profile-dir %q", record.State, err, record.ReportDir)
	}
	return nil
}

func saveLaunchRecord(dir, file string, record launchRecord) error {
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	return localstate.WriteJSON(root, file, record)
}

func readLaunchRecord(local string) (*launchRecord, error) {
	return readLaunchFile(filepath.Join(local, name), launchRecordFile)
}

func readLaunchFile(dir, file string) (*launchRecord, error) {
	root, err := os.OpenRoot(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer root.Close()
	var record launchRecord
	err = localstate.ReadJSON(root, file, launchRecordMaxBytes, &record)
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
		return nil, fmt.Errorf("invalid or unsupported launch record %q", filepath.Join(dir, file))
	}
	return &record, nil
}

func parallelProfile(local, profile string) string {
	return filepath.Join(local, name, parallelDir, parallelProfilePrefix+profile)
}

func parallelProfiles(local string) ([]string, error) {
	dir := filepath.Join(local, name, parallelDir)
	if err := ordinaryProfilePath(dir); errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	} else if err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var profiles []string
	for _, entry := range entries {
		profile, ok := strings.CutPrefix(entry.Name(), parallelProfilePrefix)
		if !ok || !parallelProfileName.MatchString(profile) {
			continue
		}
		path := filepath.Join(dir, entry.Name())
		if !entry.IsDir() {
			return nil, fmt.Errorf("parallel profile %q must be an ordinary directory", path)
		}
		profiles = append(profiles, path)
	}
	return profiles, nil
}

func (record launchRecord) matches(process game.Process) bool {
	return record.State == launchStarted && record.PID == process.PID &&
		record.CreatedFiletime100ns != 0 && record.CreatedFiletime100ns == process.CreatedTicks
}

func launchForProcess(local string, process game.Process) (*launchRecord, string, error) {
	primary, err := readLaunchRecord(local)
	if err != nil || primary != nil && primary.matches(process) {
		return primary, "", err
	}
	profiles, err := parallelProfiles(local)
	if err != nil {
		return nil, "", err
	}
	for _, profile := range profiles {
		record, err := readLaunchFile(profile, parallelRecordFile)
		if err != nil {
			return nil, "", err
		}
		if record != nil && record.matches(process) {
			if !record.ManagedProfile || record.Play || !sameDir(profile, record.ReportDir) {
				return nil, "", fmt.Errorf("parallel launch record does not match its profile directory %q", profile)
			}
			return record, strings.TrimPrefix(filepath.Base(profile), parallelProfilePrefix), nil
		}
	}
	return nil, "", nil
}

func implicitLaunch(local string, process game.Process) (*launchRecord, error) {
	record, parallel, err := launchForProcess(local, process)
	if err != nil {
		return nil, err
	}
	if parallel != "" {
		return nil, fmt.Errorf("%w %d (profile %s)", errParallelPID, process.PID, parallel)
	}
	if record != nil {
		return record, nil
	}
	profiles, err := parallelProfiles(local)
	if err != nil {
		return nil, err
	}
	for _, profile := range profiles {
		launch, err := readLaunchFile(profile, parallelRecordFile)
		if err != nil {
			return nil, err
		}
		if launch != nil && launch.State == launchIndeterminate {
			return nil, fmt.Errorf("%w %d (there is an unresolved parallel launch)", errParallelPID, process.PID)
		}
	}
	return nil, nil
}
