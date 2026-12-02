package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/amterp/agentic-arma/internal/bridge/client"
	"github.com/amterp/agentic-arma/internal/bridge/drive"
	"github.com/amterp/agentic-arma/internal/bridge/protocol"
	"github.com/amterp/agentic-arma/internal/workspace"
	"github.com/amterp/ra"
)

type openCommand struct {
	bridgeFlags
	used            *bool
	workspace, root *string
}

func registerOpen(root *ra.Cmd, stdout io.Writer) openCommand {
	cmd := newCommand("open", "Open a workspace's selected mission in the running Eden editor. Save the current mission first if it has unsaved changes.", stdout)
	return openCommand{
		used:        must(root.RegisterCmd(cmd)),
		workspace:   must(ra.NewString("workspace").SetUsage("The workspace to open.").Register(cmd)),
		root:        workspaceRootFlag(cmd),
		bridgeFlags: registerBridgeFlags(cmd, "open", "60s"),
	}
}

type openReport struct {
	workspace.Mission
	Outcome      string       `json:"outcome"`
	PID          uint32       `json:"pid"`
	Scenario     string       `json:"scenario,omitempty"`
	SettlingSave settlingSave `json:"settling_save"`
}

func (c openCommand) run(ctx context.Context, stdout, stderr io.Writer, deps Dependencies) int {
	d, ok := c.driver(stderr, deps)
	if !ok {
		return exitUsage
	}
	ctx, cancel := context.WithTimeout(ctx, d.Deadline.Sub(d.Now()))
	defer cancel()
	store, err := workspaceStore(deps, *c.root)
	if err != nil {
		return c.fail(stdout, stderr, err)
	}
	active, err := store.Active(ctx, *c.workspace)
	if err != nil {
		return c.fail(stdout, stderr, err)
	}
	defer active.Close()

	status, err := d.Status(ctx)
	if errors.Is(err, client.ErrUnavailable) {
		err = c.unavailable(ctx, deps, d.PID, err)
	}
	if err != nil {
		return c.fail(stdout, stderr, err)
	}
	switch status.Mode {
	case protocol.Eden:
	case protocol.Preview, protocol.Debrief:
		return c.fail(stdout, stderr, &drive.WrongState{Mode: status.Mode, Need: "return to Eden with `aarma preview end` before opening a workspace"})
	default:
		return c.fail(stdout, stderr, &drive.WrongState{Mode: status.Mode, Need: "return to Eden at the desktop before opening a workspace"})
	}
	d.PID = status.PID
	state, err := d.EditorState(ctx, status, protocol.EdenOpenMission)
	if err != nil {
		return c.fail(stdout, stderr, err)
	}
	report := openReport{Mission: active.Mission, PID: status.PID}
	if sameMission(state.MissionDir, active.MissionPath) {
		if _, err := claimWorkspace(ctx, deps, active, status.PID, ""); err != nil {
			return c.fail(stdout, stderr, &refused{err.Error()})
		}
		report.Outcome = "already_open"
		report.SettlingSave = settlingSave{Outcome: "not_saved", Message: fmt.Sprintf(
			"If Eden has just loaded this mission, run `aarma save --workspace %s`%s before taking its revision as settled.",
			active.Workspace, workspaceRootHint(*c.root))}
	} else {
		report, err = switchMission(ctx, deps, d, status, state, store, active)
		if err != nil {
			if errors.As(err, new(*drive.NotOpened)) {
				return c.fail(stdout, stderr, &refused{err.Error()})
			}
			var lost *client.Indeterminate
			var unconfirmed *drive.Unconfirmed
			var unselected *workspace.NotSelected
			if errors.As(err, &lost) || errors.As(err, &unconfirmed) || errors.As(err, &unselected) {
				output := map[string]any{
					"outcome": "indeterminate", "pid": status.PID, "workspace": report.Workspace, "mission_path": report.MissionPath,
					"message": err.Error() + ". Check the mission Eden has open before running open again.",
				}
				if unselected != nil {
					output["outcome"] = "opened_not_selected"
				}
				if lost != nil {
					output["id"] = lost.ID
				}
				printJSON(stdout, stderr, c.name, output)
				return exitIndeterminate
			}
			return c.fail(stdout, stderr, err)
		}
	}
	if !printJSON(stdout, stderr, c.name, report) {
		return exitIncomplete
	}
	return 0
}

func switchMission(ctx context.Context, deps Dependencies, d drive.Driver, status client.Status,
	state protocol.EdenStateReply, store workspace.Store, active workspace.ActiveMission) (openReport, error) {
	if state.ChangeSerial != state.CleanSerial {
		return openReport{}, &refused{"Eden holds unsaved changes. Save the current mission in Eden or, if you know its workspace, use `aarma save --workspace <current-workspace>`"}
	}
	profile, launched, err := linkableUserDir(ctx, deps, status.PID, state.ProfileName)
	if err != nil {
		return openReport{}, &refused{fmt.Sprintf("could not find the running game's profile: %v. Open the selected mission manually in Eden", err)}
	}
	if info, err := os.Stat(profile); err != nil || !info.IsDir() {
		return openReport{}, &refused{"the running game has no profile folder aarma can link from. Open the selected mission manually in Eden, or use aarma's managed profile on the next launch"}
	}
	files := deps.Files.orDefault()
	report := openReport{Mission: active.Mission, Outcome: "opened", PID: status.PID}
	var opened protocol.EdenStateReply
	var settled client.Status
	load := func(ctx context.Context, mission workspace.Mission) error {
		cancelClaim, err := claimWorkspace(ctx, deps, active, status.PID, mission.MissionPath)
		if err != nil {
			return &workspace.NotOpened{Err: &refused{err.Error()}}
		}
		link, err := linkMission(files, profile, mission)
		if err != nil {
			return &workspace.NotOpened{Err: errors.Join(err, cancelClaim())}
		}
		opened, settled, err = link.open(ctx, d, status, state, files, mission.MissionPath)
		if err == nil {
			report.Scenario = link.scenario
		} else if errors.As(err, new(*workspace.NotOpened)) {
			err = &workspace.NotOpened{Err: errors.Join(err, cancelClaim())}
		}
		return err
	}
	if launched.Mission != "" && sameMission(filepath.Dir(launched.Mission), active.MissionPath) {
		// Eden cannot save to the launch copy when it reopens that file
		// through a junction.
		fresh, err := store.CopyActive(ctx, active, func(ctx context.Context, candidate workspace.Candidate) error {
			if err := candidate.SourceUnchanged(ctx); err != nil {
				return &workspace.NotOpened{Err: err}
			}
			return load(ctx, candidate.Mission)
		})
		if fresh.MissionPath != "" {
			report.Mission = fresh.Mission
		}
		if err != nil {
			return report, err
		}
		active = fresh
	} else if err := load(ctx, active.Mission); err != nil {
		return report, err
	}
	guarded := d.Expecting(opened)
	guarded.Expect.SaveCount = &opened.SaveCount
	save, revision := settleHeld(ctx, guarded, settled, held{active, opened})
	report.SettlingSave = save
	if revision != "" {
		report.RevisionSHA256 = revision
		if err := active.NoteRevision(revision, d.Now()); err != nil {
			report.SettlingSave.Message = "The revision was not noted in the workspace: " + err.Error()
		}
	}
	return report, nil
}

func (c openCommand) unavailable(ctx context.Context, deps Dependencies, pid uint32, cause error) error {
	if deps.Game == nil {
		return cause
	}
	sid, err := deps.Game.UserSID()
	if err != nil {
		return fmt.Errorf("%w. Could not identify this user: %v", cause, err)
	}
	processes, err := deps.Game.Processes(ctx)
	if err != nil {
		return fmt.Errorf("%w. Could not list running games: %v", cause, err)
	}
	running := false
	for _, process := range processes {
		if process.OwnerSID != sid {
			continue
		}
		if pid == 0 || process.PID == pid {
			return fmt.Errorf("%w. The game is running. Enter Eden at the desktop if the game is at the main menu, or wait for `aarma status` if it is still loading", cause)
		}
		running = true
	}
	if running {
		return fmt.Errorf("%w. No game for this user has PID %d. Use `aarma status` to identify the running game", cause, pid)
	}
	return fmt.Errorf("%w. No game is running for this user. Start it with `aarma launch --workspace %s`%s", cause, *c.workspace, workspaceRootHint(*c.root))
}

func workspaceRootHint(root string) string {
	if root == "" {
		return ""
	}
	return " with the same --workspace-root"
}
