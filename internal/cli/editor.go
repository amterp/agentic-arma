package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/amterp/agentic-arma/internal/bridge/client"
	"github.com/amterp/agentic-arma/internal/bridge/drive"
	"github.com/amterp/agentic-arma/internal/bridge/protocol"
	"github.com/amterp/agentic-arma/internal/game"
	"github.com/amterp/agentic-arma/internal/gamelog"
	"github.com/amterp/agentic-arma/internal/winfs"
	"github.com/amterp/agentic-arma/internal/workspace"
	"github.com/amterp/ra"
)

// FileSystem is what the workspace commands need beyond ordinary file
// calls. The zero value uses the operating system's.
type FileSystem struct {
	// Link makes a directory junction; Unlink removes one and nothing else.
	Link   func(link, target string) error
	Unlink func(link string) error
	// WriteLocked reports whether another process holds a file against
	// writers.
	WriteLocked func(path string) (bool, error)
}

func (files FileSystem) orDefault() FileSystem {
	if files.Link == nil {
		files.Link, files.Unlink = winfs.Link, winfs.Unlink
	}
	if files.WriteLocked == nil {
		files.WriteLocked = winfs.WriteLocked
	}
	return files
}

// refused is a command declining to act because of what it found. Nothing
// was sent to the game.
type refused struct{ reason string }

func (e *refused) Error() string { return e.reason + ". Nothing was sent" }

// workspaceFlags tie a command to a workspace: it then acts only while
// Eden has that workspace's selected mission open.
type workspaceFlags struct {
	workspace, root *string
}

func registerWorkspaceFlags(cmd *ra.Cmd) workspaceFlags {
	return workspaceFlags{
		workspace: must(ra.NewString("workspace").SetOptional(true).SetFlagOnly(true).
			SetUsage("Act only while Eden has this workspace's selected mission open; the game itself refuses otherwise.").Register(cmd)),
		root: workspaceRootFlag(cmd),
	}
}

// sameMission reports whether the folder the game names is the folder of the
// mission file. The game lower-cases paths and may name the folder through
// a junction, so the files are compared, never the spellings.
func sameMission(reportedDir, missionPath string) bool {
	if reportedDir == "" {
		return false
	}
	return sameDir(reportedDir, filepath.Dir(missionPath))
}

// sameDir compares two folders by identity. Comparing a file inside them
// would not do: two folders can share one file through a hard link.
func sameDir(a, b string) bool {
	first, err := os.Stat(a)
	if err != nil {
		return false
	}
	second, err := os.Stat(b)
	return err == nil && first.IsDir() && os.SameFile(first, second)
}

// unlinkOthers removes the links in a missions folder that lead into one of
// the given folders, except keep. A link is judged by where it leads, never
// by its name: another workspace's name can begin with this one's.
func unlinkOthers(files FileSystem, missionsDir, keep string, owned func(target string) bool) {
	entries, err := os.ReadDir(missionsDir)
	if err != nil {
		return
	}
	for _, entry := range entries {
		link := filepath.Join(missionsDir, entry.Name())
		if link != keep && strings.HasPrefix(entry.Name(), linkPrefix) && owned(link) {
			_ = files.Unlink(link)
		}
	}
}

// linkableUserDir is the folder of the running game's profile that aarma
// may add a link to its missions folder in, or "" if there is none: the
// game must be the very process launch started, either with a profile
// directory aarma chose or on the player's own profile to play.
func linkableUserDir(ctx context.Context, deps Dependencies, pid uint32, profileName string) (string, *launchRecord, error) {
	record, err := launchForPID(ctx, deps, pid)
	if err != nil || record == nil || !record.ManagedProfile && !record.Play {
		return "", nil, err
	}
	profile, err := profileUserDir(deps, record, profileName)
	return profile, record, err
}

// profileUserDir is the folder holding the named profile's missions and
// Screenshots folders for the game a launch record describes.
func profileUserDir(deps Dependencies, record *launchRecord, profileName string) (string, error) {
	if record.ManagedProfile {
		return filepath.Join(record.ReportDir, "Users", profileName), nil
	}
	documents, err := deps.Game.Documents()
	if err != nil {
		return "", fmt.Errorf("could not find the Documents folder that holds the player's own profile: %w", err)
	}
	return gamelog.OwnProfileDir(documents, profileName)
}

// held is a workspace's selected mission while Eden has it open. The
// workspace stays locked until Close.
type held struct {
	workspace.ActiveMission
	state protocol.EdenStateReply
}

// hold confirms Eden has the workspace's selected mission open. The
// returned driver's writes carry that mission and load, so the addon
// refuses them if Eden has opened anything else by the time they arrive.
// With clean, they also carry the change serial, so an edit refuses them.
func (flags workspaceFlags) hold(ctx context.Context, deps Dependencies, d drive.Driver, status client.Status, exact bool,
	needs ...protocol.Operation) (held, drive.Driver, error) {
	store, err := workspaceStore(deps, *flags.root)
	if err != nil {
		return held{}, d, err
	}
	active, err := store.Active(ctx, *flags.workspace)
	if err != nil {
		return held{}, d, err
	}
	if deps.selection != nil {
		if _, _, err := workspaceClaimForGame(ctx, deps, active, status.PID, ""); err != nil {
			active.Close()
			return held{}, d, &refused{err.Error()}
		}
	}
	mission, guarded, err := holdOpen(ctx, d, status, active, exact, needs...)
	if err != nil {
		active.Close()
	}
	return mission, guarded, err
}

// holdOpen is hold for a workspace the caller has already locked.
func holdOpen(ctx context.Context, d drive.Driver, status client.Status, active workspace.ActiveMission, exact bool,
	needs ...protocol.Operation) (held, drive.Driver, error) {
	state, err := d.EditorState(ctx, status, needs...)
	if err != nil {
		return held{}, d, err
	}
	if !sameMission(state.MissionDir, active.MissionPath) {
		return held{}, d, &refused{fmt.Sprintf("Eden has %q open, which is not workspace %q's selected mission %s. Use `aarma open %s` to switch in Eden",
			state.MissionDir, active.Workspace, active.MissionPath, active.Workspace)}
	}
	d = d.Expecting(state)
	if !exact {
		d.Expect.ChangeSerial = nil
	}
	return held{active, state}, d, nil
}

// settlingSave is the save a command makes once Eden has opened a
// workspace's copy. Eden's first save after it loads a mission can rewrite
// it with nothing edited: the mission's sourceName becomes the name the
// copy was opened under, and a -0 can become 0. Without this save, the
// first save of the session would move the revision.
type settlingSave struct {
	// Outcome is a save's outcome, or "not_saved" when none was made.
	Outcome         string `json:"outcome"`
	ContentsChanged *bool  `json:"contents_changed,omitempty"`
	Message         string `json:"message,omitempty"`
}

func unsettledSave(active workspace.ActiveMission, outcome, why string) (settlingSave, string) {
	return settlingSave{Outcome: outcome, Message: why + " The first save may change the mission with nothing edited, and move its revision. Run `save --workspace " + active.Workspace + "` before taking a revision as settled."}, ""
}

// settle saves the locked workspace's selected mission if Eden has it open
// with nothing unsaved, and returns the revision after the save, or ""
// when there was no confirmed save.
func settle(ctx context.Context, d drive.Driver, active workspace.ActiveMission) (settlingSave, string) {
	status, err := d.Status(ctx)
	if err != nil {
		return unsettledSave(active, "not_saved", "The bridge did not answer, so the mission Eden opened was not saved: "+err.Error()+".")
	}
	if status.Mode != protocol.Eden {
		return unsettledSave(active, "not_saved", fmt.Sprintf("The game is in %q, so the mission Eden opened was not saved.", status.Mode))
	}
	// Exact: an edit made since the load refuses the save, so nobody's
	// change is saved for them.
	mission, guarded, err := holdOpen(ctx, d, status, active, true, protocol.EdenSave)
	if err != nil {
		return unsettledSave(active, "not_saved", "The mission Eden has open was not confirmed to be the workspace's, so it was not saved: "+err.Error()+".")
	}
	return settleHeld(ctx, guarded, status, mission)
}

func settleHeld(ctx context.Context, guarded drive.Driver, status client.Status, mission held) (settlingSave, string) {
	active := mission.ActiveMission
	if mission.state.ChangeSerial != mission.state.CleanSerial {
		return unsettledSave(active, "not_saved", "Eden holds changes nobody has saved, so the mission was not saved for them.")
	}
	saved, err := saveMission(ctx, guarded, status)
	if err != nil {
		return unsettledSave(active, "not_saved", "The save was not confirmed: "+err.Error()+".")
	}
	if saved.Outcome != "saved" {
		return unsettledSave(active, saved.Outcome, saved.Message)
	}
	report := settlingSave{Outcome: saved.Outcome, ContentsChanged: &saved.Changed}
	revision, err := active.Revision(ctx)
	if err != nil {
		report.Message = "The mission was saved, and the workspace's revision could not be read afterward: " + err.Error()
		return report, ""
	}
	return report, revision
}

const revisionConfirmed = "confirmed"

// revisionRan says which revision of a workspace a preview ran, and how
// far that is known. Only "confirmed" ties the preview to the digest.
type revisionRan struct {
	RevisionSHA256 string
	// Ran is "confirmed", "editor_unsaved" or "unknown"; Why says why it
	// is not confirmed.
	Ran, Why string
}

// previewOf starts a preview of the held mission with the guarded driver
// and says whether it ran the revision the held mission names. The caller
// keeps the workspace held, so no other command can stage or select a copy
// while the preview starts.
func previewOf(ctx context.Context, deps Dependencies, mission held, guarded drive.Driver, status client.Status) (client.Status, drive.Started, revisionRan, error) {
	before := mission.RevisionSHA256
	ran := revisionRan{RevisionSHA256: before, Ran: revisionConfirmed}
	// The game refuses writers on every mission file it has read, which is
	// what keeps the file Eden loaded from changing behind it.
	locked, lockErr := deps.Files.orDefault().WriteLocked(mission.MissionPath)
	status, started, err := guarded.PreviewStartFrom(ctx, status)
	if err != nil {
		return status, started, ran, err
	}
	after, afterErr := mission.Revision(ctx)
	switch {
	case mission.state.ChangeSerial != mission.state.CleanSerial:
		ran.Ran, ran.Why = "editor_unsaved", "Eden held changes it had not saved, and a preview runs what Eden holds. No file has what this preview is running. Run `save`, then start the preview again."
	case started.Origin != drive.OriginConfirmed:
		ran.Ran, ran.Why = "unknown", "The addon in the game is older than this program and cannot say which request started the preview, so the preview may be one someone else started."
	case lockErr != nil || !locked:
		ran.Ran, ran.Why = "unknown", "The game does not hold the mission file against writers, so the file could have changed since Eden read it."
	case afterErr != nil || after != before:
		ran.Ran, ran.Why = "unknown", "The workspace's files or its selected mission changed while the preview was starting."
	}
	return status, started, ran, nil
}

// copyOpener asks the running game to open a staged mission copy.
type copyOpener struct {
	deps           Dependencies
	driver         drive.Driver
	discardUnsaved bool
	// scenario is the name Eden opened the copy under; note says why it
	// was not asked to.
	scenario, note string
	// What the new copy cost: its size, and when the store began, finished
	// copying, and Eden finished loading.
	copiedBytes                 int64
	began, copied, loadedByEden time.Time
	settled                     *settlingSave
}

// settle makes the settling save once Eden has opened the selected copy,
// and returns the mission with the revision that save left.
func (o *copyOpener) settle(ctx context.Context, store workspace.Store, mission workspace.Mission) workspace.Mission {
	if o.scenario == "" {
		return mission
	}
	active, err := store.Active(ctx, mission.Workspace)
	if err != nil {
		o.settled = &settlingSave{Outcome: "not_saved", Message: "The workspace could not be locked for the save after the open: " + err.Error() + ". Run `save --workspace " + mission.Workspace + "` before taking a revision as settled."}
		return mission
	}
	defer active.Close()
	report, revision := settle(ctx, o.driver, active)
	o.settled = &report
	if revision != "" {
		mission.MissionPath, mission.RevisionSHA256 = active.MissionPath, revision
	}
	return mission
}

func treeBytes(dir string) (total int64) {
	_ = filepath.WalkDir(dir, func(_ string, entry fs.DirEntry, err error) error {
		if info, infoErr := entry.Info(); err == nil && infoErr == nil && info.Mode().IsRegular() {
			total += info.Size()
		}
		return nil
	})
	return total
}

const linkPrefix = "aarma-"

type missionLink struct {
	path, scenario string
	created        bool
}

// Each copy needs its own link name because the game keeps reading the
// folder the name first led to.
func linkMission(files FileSystem, profile string, mission workspace.Mission) (missionLink, error) {
	missions := filepath.Join(profile, "missions")
	if err := os.MkdirAll(missions, 0700); err != nil {
		return missionLink{}, err
	}
	copyDir := filepath.Dir(mission.MissionPath)
	linkName := linkPrefix + mission.Workspace + "-" + strings.TrimPrefix(filepath.Base(filepath.Dir(copyDir)), "copy-") + filepath.Ext(copyDir)
	link := missionLink{path: filepath.Join(missions, linkName), scenario: `missions\` + linkName}
	err := files.Link(link.path, copyDir)
	if err == nil {
		link.created = true
	} else if !errors.Is(err, fs.ErrExist) || !sameDir(link.path, copyDir) {
		return missionLink{}, err
	}
	return link, nil
}

func (link missionLink) open(ctx context.Context, d drive.Driver, status client.Status, state protocol.EdenStateReply,
	files FileSystem, missionPath string) (protocol.EdenStateReply, client.Status, error) {
	guarded := d.Expecting(state)
	guarded.Expect.SaveCount = &state.SaveCount
	opened, settled, err := guarded.OpenMission(ctx, status, link.scenario)
	if err != nil {
		var lost *client.Indeterminate
		var unconfirmed *drive.Unconfirmed
		if !errors.As(err, &lost) && !errors.As(err, &unconfirmed) {
			if link.created {
				_ = files.Unlink(link.path)
			}
			err = &workspace.NotOpened{Err: err}
		}
		return opened, settled, err
	}
	if !sameMission(opened.MissionDir, missionPath) {
		return opened, settled, &drive.Unconfirmed{
			Sent: "the request to open " + link.scenario, Waiting: "Eden to report the selected mission",
			Last: &settled, Err: fmt.Errorf("Eden reported %q", opened.MissionDir),
		}
	}
	return opened, settled, nil
}

// open is a workspace.Open. The engine opens a mission only by name from
// the profile's missions folder, so the copy gets a junction there.
func (o *copyOpener) open(ctx context.Context, candidate workspace.Candidate) error {
	untouched := func(format string, args ...any) error {
		return &workspace.NotOpened{Err: &refused{fmt.Sprintf(format, args...)}}
	}
	d := o.driver
	o.copied, o.copiedBytes = d.Now(), treeBytes(filepath.Dir(candidate.MissionPath))
	claim, err := candidate.GameClaim()
	if err != nil {
		return &workspace.NotOpened{Err: err}
	}
	if claim.Task != "" {
		return &workspace.NotOpened{Err: checkWorkspaceClaim(claim, candidate.GameClaimPath(), game.Process{}, nil)}
	}
	running, listErr := ownedGames(ctx, o.deps.Game)
	if listErr == nil {
		holder, exists := findGame(running, claim.PID)
		held := exists && processClaim(holder) == claim
		if held && d.PID != 0 && d.PID != holder.PID {
			return untouched("the workspace is held by pid %d until that game exits", holder.PID)
		}
		if !held && d.PID == 0 && allGamesClaimed(o.deps, running) {
			for _, mission := range candidate.Copies {
				if sameDir(filepath.Dir(mission), filepath.Dir(candidate.MissionPath)) {
					continue
				}
				locked, err := o.deps.Files.orDefault().WriteLocked(mission)
				if err != nil || locked {
					return untouched("could not confirm the workspace is idle: mission file %q may be held open. Select the workspace's game with --pid", mission)
				}
			}
			o.note = "No running game holds this workspace. The new copy was selected on disk."
			return nil
		}
	}
	status, err := d.Status(ctx)
	if errors.Is(err, client.ErrUnavailable) {
		// No bridge is not no game: a game that is still loading, or whose
		// addon failed, may hold the selected copy open.
		running, listErr := ownedGames(ctx, o.deps.Game)
		if len(running) != 0 && d.PID == 0 {
			return untouched("a game is running and its bridge did not answer (%v). Use `aarma games` and wait for the selected bridge to answer", err)
		}
		if listErr != nil || d.PID != 0 {
			return untouched("the game could not be asked to open the new copy (%v). Use `aarma games` and wait for the selected bridge to answer", err)
		}
		o.note = "No game answered, so none was asked to open the new copy. The next `launch --workspace` opens it."
		return nil
	}
	if err != nil {
		return &workspace.NotOpened{Err: fmt.Errorf("a game may be running and did not answer: %w. Nothing was sent", err)}
	}
	d.PID = status.PID
	if status.Mode != protocol.Eden {
		return untouched("the game is in %q, and a mission is opened from the editor. End the preview first", status.Mode)
	}
	state, err := d.EditorState(ctx, status, protocol.EdenOpenMission)
	if err != nil {
		return &workspace.NotOpened{Err: err}
	}
	holdsWorkspace := false
	for _, mission := range candidate.Copies {
		holdsWorkspace = holdsWorkspace || sameMission(state.MissionDir, mission)
	}
	if !holdsWorkspace {
		return untouched("the game has %q open, which is no copy of workspace %q. Use `aarma open %s` to switch in Eden", state.MissionDir, candidate.Workspace, candidate.Workspace)
	}
	if err := candidate.SourceUnchanged(ctx); err != nil {
		return &workspace.NotOpened{Err: err}
	}
	if state.ChangeSerial != state.CleanSerial && !o.discardUnsaved {
		return untouched("Eden holds changes it has not saved, and opening the new copy would drop them. Run `save` first, or pass --discard-unsaved")
	}
	profile, _, err := linkableUserDir(ctx, o.deps, status.PID, state.ProfileName)
	if err != nil {
		return untouched("this game runs on the player's own profile and its folder was not found (%v), so the new copy has no missions folder to be linked from. Stop the game and run `launch --play --workspace` again, or `launch --workspace` for aarma's own profile", err)
	}
	if info, statErr := os.Stat(profile); profile == "" || statErr != nil || !info.IsDir() {
		return untouched("this game was not started by `launch` with a profile directory of aarma's own, or with --play on the player's own profile, so there is no missions folder aarma may add a link to. Stop the game and run `launch --workspace`, or `launch --play --workspace` to play")
	}
	files := o.deps.Files.orDefault()
	cancelClaim, err := claimWorkspace(ctx, o.deps, candidate, status.PID, "")
	if err != nil {
		return &workspace.NotOpened{Err: err}
	}
	link, err := linkMission(files, profile, candidate.Mission)
	if err != nil {
		return &workspace.NotOpened{Err: errors.Join(err, cancelClaim())}
	}
	if _, _, err := link.open(ctx, d, status, state, files, candidate.MissionPath); err != nil {
		if errors.As(err, new(*workspace.NotOpened)) {
			return &workspace.NotOpened{Err: errors.Join(err, cancelClaim())}
		}
		return err
	}
	o.scenario, o.loadedByEden = link.scenario, d.Now()
	// Links to copies Eden no longer has open only clutter its mission list.
	unlinkOthers(files, filepath.Dir(link.path), link.path, func(other string) bool {
		for _, mission := range candidate.Copies {
			if sameDir(other, filepath.Dir(mission)) {
				return true
			}
		}
		return false
	})
	return nil
}

// copyResult prints what a sync or restore did and returns its exit code.
func (o *copyOpener) result(stdout, stderr io.Writer, command string, mission workspace.Mission, err error) int {
	output := struct {
		workspace.Mission
		Outcome      string `json:"outcome"`
		OpenedInGame bool   `json:"opened_in_game"`
		Scenario     string `json:"scenario,omitempty"`
		// A new copy costs one full copy of the mission, which stays on disk,
		// and one mission load in Eden.
		CopiedBytes   *int64        `json:"copied_bytes,omitempty"`
		CopyElapsedMS *int64        `json:"copy_elapsed_ms,omitempty"`
		LoadElapsedMS *int64        `json:"eden_load_elapsed_ms,omitempty"`
		SettlingSave  *settlingSave `json:"settling_save,omitempty"`
		Message       string        `json:"message,omitempty"`
	}{Mission: mission, Outcome: "selected", OpenedInGame: o.scenario != "", Scenario: o.scenario, SettlingSave: o.settled, Message: o.note}
	if !o.copied.IsZero() {
		copyMS := o.copied.Sub(o.began).Milliseconds()
		output.CopiedBytes, output.CopyElapsedMS = &o.copiedBytes, &copyMS
	}
	if !o.loadedByEden.IsZero() {
		loadMS := o.loadedByEden.Sub(o.copied).Milliseconds()
		output.LoadElapsedMS = &loadMS
	}
	var untouched *workspace.NotOpened
	var unselected *workspace.NotSelected
	code := 0
	switch {
	case err == nil:
	case errors.As(err, &untouched):
		fmt.Fprintf(stderr, "%s %s: %v. The workspace is unchanged\n", name, command, err)
		return exitFailed
	case errors.As(err, &unselected):
		output.Outcome, output.OpenedInGame, code = "opened_not_selected", true, exitIndeterminate
		output.Message = fmt.Sprintf("Eden opened the new copy, and the workspace still selects %s: %v. Both copies are kept. Run the command again.", unselected.Selected, unselected.Err)
	case mission.MissionPath != "":
		output.Outcome, code = "indeterminate", exitIndeterminate
		output.Message = fmt.Sprintf("The game was asked to open the new copy and was not seen to hold it: %v. The workspace still selects the copy it had; the new copy is kept at the path above in case Eden has it open. Check with `status`, then run the command again.", err)
	default:
		return liveError(stderr, command, err)
	}
	if !printJSON(stdout, stderr, command, output) {
		return exitIncomplete
	}
	return code
}

type restoreCommand struct {
	bridgeFlags
	used                  *bool
	workspace, checkpoint *string
	root                  *string
	discardUnsaved        *bool
}

func discardFlag(cmd *ra.Cmd) *bool {
	return must(ra.NewBool("discard-unsaved").SetFlagOnly(true).
		SetUsage("Open the new copy even if Eden holds changes it has not saved. They are lost.").Register(cmd))
}

func registerRestore(root *ra.Cmd, stdout io.Writer) restoreCommand {
	cmd := newCommand("restore", "Make a checkpoint the workspace's mission again: copy it, have Eden open the copy, then select it. Costs one full copy of the mission and one mission load; refused while Eden holds unsaved changes.", stdout)
	return restoreCommand{
		used:           must(root.RegisterCmd(cmd)),
		workspace:      must(ra.NewString("workspace").SetUsage("The workspace name.").Register(cmd)),
		checkpoint:     must(ra.NewString("checkpoint").SetUsage("The checkpoint to restore.").Register(cmd)),
		root:           workspaceRootFlag(cmd),
		discardUnsaved: discardFlag(cmd),
		bridgeFlags:    registerBridgeFlags(cmd, "restore", "60s"),
	}
}

func (c restoreCommand) run(ctx context.Context, stdout, stderr io.Writer, deps Dependencies) int {
	d, ok := c.driver(stderr, deps)
	if !ok {
		return exitUsage
	}
	store, err := workspaceStore(deps, *c.root)
	if err != nil {
		return liveError(stderr, "restore", err)
	}
	opener := &copyOpener{deps: deps, driver: d, discardUnsaved: *c.discardUnsaved, began: d.Now()}
	mission, err := store.Restore(ctx, *c.workspace, *c.checkpoint, opener.open)
	if err == nil {
		mission = opener.settle(ctx, store, mission)
	}
	return opener.result(stdout, stderr, "restore", mission, err)
}
