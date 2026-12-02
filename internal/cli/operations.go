package cli

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"image/png"
	"io"
	"math"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/amterp/agentic-arma/internal/bridge/client"
	"github.com/amterp/agentic-arma/internal/bridge/drive"
	"github.com/amterp/agentic-arma/internal/bridge/protocol"
	"github.com/amterp/agentic-arma/internal/eden"
	"github.com/amterp/agentic-arma/internal/gamelog"
	"github.com/amterp/ra"
)

// bridgeFlags are the flags of every command that acts through the bridge.
type bridgeFlags struct {
	name    string
	pid     *int64
	timeout *string
}

func registerBridgeFlags(cmd *ra.Cmd, command, defaultTimeout string) bridgeFlags {
	return bridgeFlags{
		name: command,
		pid: must(ra.NewInt64("pid").SetOptional(true).SetFlagOnly(true).
			SetMin(1, true).SetMax(maxPID, true).SetUsage("Arma 3 process ID.").Register(cmd)),
		timeout: must(ra.NewString("timeout").SetDefault(defaultTimeout).SetFlagOnly(true).
			SetUsage("Time allowed for the whole command, with units.").Register(cmd)),
	}
}

const maxCommandTimeout = 10 * time.Minute

func (flags bridgeFlags) driver(stderr io.Writer, deps Dependencies) (drive.Driver, bool) {
	duration, err := time.ParseDuration(*flags.timeout)
	if err == nil && (duration < client.MinExecTimeout || duration > maxCommandTimeout) {
		err = fmt.Errorf("must be between %s and %s", client.MinExecTimeout, maxCommandTimeout)
	}
	if err != nil {
		fmt.Fprintf(stderr, "%s %s: invalid --timeout: %q\n", name, flags.name, err.Error())
		return drive.Driver{}, false
	}
	bridge := deps.Bridge
	if bridge.Dial == nil {
		bridge = client.NewLocal()
	}
	return drive.Driver{Bridge: bridge, PID: uint32(*flags.pid), Sleep: deps.Clock.Sleep, Now: deps.Clock.Now,
		Deadline: deps.Clock.Now().Add(duration)}, true
}

// fail reports why a command stopped. Exit 4 means a request reached the
// game and its effect is not known; it must not be sent again blindly.
func (flags bridgeFlags) fail(stdout, stderr io.Writer, err error) int {
	var lost *client.Indeterminate
	var unconfirmed *drive.Unconfirmed
	var rejected *drive.Rejected
	var wrongState *drive.WrongState
	switch {
	case errors.As(err, &lost):
		printJSON(stdout, stderr, flags.name, map[string]any{"id": lost.ID, "outcome": "indeterminate", "message": lost.Error()})
		return exitIndeterminate
	case errors.As(err, &unconfirmed):
		printJSON(stdout, stderr, flags.name, map[string]any{"outcome": "indeterminate", "message": unconfirmed.Error()})
		return exitIndeterminate
	case errors.As(err, &rejected), errors.As(err, &wrongState), errors.As(err, new(*refused)),
		errors.As(err, new(*drive.NotOwnPreview)), errors.As(err, new(*drive.OriginUnchecked)):
		fmt.Fprintf(stderr, "%s %s: %s\n", name, flags.name, err.Error())
		return exitFailed
	}
	fmt.Fprintf(stderr, "%s %s: %s\n", name, flags.name, err.Error())
	return exitIncomplete
}

func printJSON(stdout, stderr io.Writer, command string, value any) bool {
	if err := json.NewEncoder(stdout).Encode(value); err != nil {
		fmt.Fprintf(stderr, "%s %s: could not write the result: %v\n", name, command, err)
		return false
	}
	return true
}

type editCommand struct {
	bridgeFlags
	workspaceFlags
	used      *bool
	entity    *int
	attribute *string
	value     *string
}

func registerEdit(root *ra.Cmd, stdout io.Writer) editCommand {
	cmd := newCommand("edit", "Change one attribute of an entity in Eden and report what the engine holds afterward.", stdout)
	return editCommand{
		used: must(root.RegisterCmd(cmd)),
		entity: must(ra.NewInt("entity-id").SetMin(0, true).SetMax(protocol.MaxEdenID, true).
			SetUsage("The entity's Eden ID.").Register(cmd)),
		attribute: must(ra.NewString("attribute").SetUsage("The attribute's name, such as name or position.").Register(cmd)),
		value: must(ra.NewString("value").
			SetUsage(`The new value as JSON: a string, a boolean, a number, or an array of those. A string needs its quotes: '"alpha"'.`).Register(cmd)),
		bridgeFlags: registerBridgeFlags(cmd, "edit", "10s"), workspaceFlags: registerWorkspaceFlags(cmd),
	}
}

// heightStepNote explains a held height that differs from the asked one
// by no more than eden.HeightStepM.
const heightStepNote = "The height held differs from the one asked by less than a millimeter, which is within the rounding of the engine's 32-bit floats. match treats that as the same position."

func (c editCommand) run(ctx context.Context, stdout, stderr io.Writer, deps Dependencies) int {
	asked := json.RawMessage(*c.value)
	expected, err := protocol.Received(asked)
	if err != nil || *c.attribute == "" {
		if err == nil {
			err = errors.New("the attribute name is empty")
		}
		fmt.Fprintf(stderr, "%s edit: %v. Nothing was sent\n", name, err)
		return exitUsage
	}
	d, ok := c.driver(stderr, deps)
	if !ok {
		return exitUsage
	}
	status, err := d.Status(ctx)
	if err != nil {
		return c.fail(stdout, stderr, err)
	}
	if *c.workspace != "" {
		mission, guarded, err := c.hold(ctx, deps, d, status, false, protocol.EdenSetAttribute)
		if err != nil {
			return c.fail(stdout, stderr, err)
		}
		defer mission.Close()
		d = guarded
	}
	reply, err := drive.Send[protocol.EdenSetAttributeRequest, protocol.EdenSetAttributeReply](ctx, d, status, protocol.EdenSetAttribute,
		func(action protocol.Action) protocol.EdenSetAttributeRequest {
			return protocol.EdenSetAttributeRequest{Action: action, EntityID: *c.entity, Attribute: *c.attribute, Value: asked}
		})
	if err != nil {
		return c.fail(stdout, stderr, err)
	}
	output := struct {
		EntityID  int             `json:"entity_id"`
		Attribute string          `json:"attribute"`
		Asked     json.RawMessage `json:"asked"`
		Received  any             `json:"received"`
		Held      any             `json:"held"`
		Found     bool            `json:"found"`
		Accepted  bool            `json:"accepted"`
		Match     bool            `json:"match"`
		Notes     []string        `json:"notes"`
	}{*c.entity, *c.attribute, asked, reply.Received.Display(), reply.Held.Display(), reply.Found, reply.Accepted,
		reply.Found && reply.Received.Equal(reply.Held), []string{}}
	if reply.Found && !output.Match && eden.IsPosition(*c.attribute) && eden.SamePosition(reply.Received, reply.Held) {
		output.Match = true
		output.Notes = append(output.Notes, heightStepNote)
	}
	switch {
	case !reply.Found:
		output.Notes = append(output.Notes, "No entity has this ID. Nothing was changed.")
	case reply.Held.Kind == "nil":
		output.Notes = append(output.Notes, "The entity holds no value under this attribute name after the write. The engine reports a write as accepted whether or not the attribute exists.")
	case !output.Match:
		output.Notes = append(output.Notes, "The engine holds a different value from the one it received. The write happened; the engine changed or refused the value.")
	}
	if !reply.Received.Equal(expected) {
		output.Notes = append(output.Notes, "The engine decoded a different value from the one sent.")
	}
	if rounded(asked) {
		output.Notes = append(output.Notes, "The engine keeps numbers as 32-bit floats, so it received a rounded number. match compares what it received with what it holds.")
	}
	if reply.Found && strings.EqualFold(*c.attribute, eden.TriggerType) {
		if note := effectConditionNote(ctx, d, status, *c.entity); note != "" {
			output.Notes = append(output.Notes, note)
		}
	}
	if !printJSON(stdout, stderr, "edit", output) {
		return exitIncomplete
	}
	if !output.Match || !reply.Accepted {
		return exitFailed
	}
	return 0
}

// effectConditionNote reads a trigger's effect condition after its type was
// written, since the engine overwrites it with the type, and warns unless it
// still holds true.
func effectConditionNote(ctx context.Context, d drive.Driver, status client.Status, entityID int) string {
	reply, err := drive.Send[protocol.EdenAttributesRequest, protocol.EdenAttributesReply](ctx, d, status, protocol.EdenAttributes,
		func(action protocol.Action) protocol.EdenAttributesRequest {
			return protocol.EdenAttributesRequest{Action: action, EntityID: entityID, Attributes: []string{eden.TriggerEffectCondition}}
		})
	if err == nil && reply.Found && reply.Kind != "trigger" {
		return ""
	}
	if err != nil || !reply.Found || len(reply.Held) != 1 {
		return fmt.Sprintf("Writing the type also sets effectCondition to the type's text in the engine, and it could not be read back. "+
			"Read it with `attributes %d effectCondition`.", entityID)
	}
	held := reply.Held[0].Held
	if held.Kind == "s" && held.Text == "true" {
		return ""
	}
	return fmt.Sprintf("The engine also set effectCondition to %v, because writing the type sets it to the type's text. "+
		"It raises a script error when the trigger activates. `trigger --type` writes it back, or set it with "+
		"`edit %d effectCondition '\"true\"'`.", held.Display(), entityID)
}

// rounded reports whether any number in a JSON value is not exactly a
// 32-bit float.
func rounded(raw json.RawMessage) bool {
	var decoded any
	if json.Unmarshal(raw, &decoded) != nil {
		return false
	}
	var walk func(any) bool
	walk = func(value any) bool {
		switch value := value.(type) {
		case float64:
			return float64(float32(value)) != value && !math.IsInf(float64(float32(value)), 0)
		case []any:
			for _, item := range value {
				if walk(item) {
					return true
				}
			}
		}
		return false
	}
	return walk(decoded)
}

type saveCommand struct {
	bridgeFlags
	workspaceFlags
	used *bool
}

func registerSave(root *ra.Cmd, stdout io.Writer) saveCommand {
	cmd := newCommand("save", "Save the mission Eden has open, and confirm the game reported the save and rewrote the file.", stdout)
	return saveCommand{used: must(root.RegisterCmd(cmd)), bridgeFlags: registerBridgeFlags(cmd, "save", "20s"),
		workspaceFlags: registerWorkspaceFlags(cmd)}
}

type fileState struct {
	SizeBytes int64  `json:"size_bytes"`
	Modified  string `json:"modified"`
	SHA256    string `json:"sha256"`
}

func readFileState(path string) (fileState, error) {
	body, err := os.ReadFile(path)
	if err != nil {
		return fileState{}, err
	}
	info, err := os.Stat(path)
	if err != nil {
		return fileState{}, err
	}
	digest := sha256.Sum256(body)
	return fileState{int64(len(body)), info.ModTime().UTC().Format(time.RFC3339Nano), hex.EncodeToString(digest[:])}, nil
}

func (c saveCommand) run(ctx context.Context, stdout, stderr io.Writer, deps Dependencies) int {
	d, ok := c.driver(stderr, deps)
	if !ok {
		return exitUsage
	}
	status, err := d.Status(ctx)
	if err != nil {
		return c.fail(stdout, stderr, err)
	}
	var saving *held
	if *c.workspace != "" {
		selected, guarded, err := c.hold(ctx, deps, d, status, false, protocol.EdenSave)
		if err != nil {
			return c.fail(stdout, stderr, err)
		}
		// Held to the end, so the revision printed is of the copy this
		// command saved and not of one selected meanwhile.
		defer selected.Close()
		d, saving = guarded, &selected
	}
	output, err := saveMission(ctx, d, status)
	var notSent *saveNotSent
	if errors.As(err, &notSent) {
		fmt.Fprintf(stderr, "%s save: %s\n", name, notSent.message)
		return notSent.code
	}
	if err != nil {
		return c.fail(stdout, stderr, err)
	}
	code := 0
	switch output.Outcome {
	case "indeterminate":
		code = exitIndeterminate
	case "not_saved":
		code = exitFailed
	}
	if *c.workspace != "" && output.Outcome == "saved" {
		revision, err := saving.Revision(ctx)
		if err != nil {
			output.Message = "The mission was saved, and the workspace's revision could not be read afterward: " + err.Error()
			code = exitIncomplete
		}
		output.Workspace, output.RevisionSHA256 = saving.Workspace, revision
		if err == nil {
			// Best effort: without it a later playthrough reads the weaker
			// files_changed_since, which is still true.
			_ = saving.NoteRevision(revision, deps.Clock.Now())
		}
	}
	if !printJSON(stdout, stderr, "save", output) {
		return exitIncomplete
	}
	return code
}

// saveReport is what a save established. Only the outcome "saved" means
// the game reported this save, the file was rewritten, and no other save
// came between.
type saveReport struct {
	Outcome      string     `json:"outcome"`
	MissionName  string     `json:"mission_name"`
	File         string     `json:"file"`
	GameReported bool       `json:"game_reported_save"`
	Rewritten    bool       `json:"file_rewritten"`
	Changed      bool       `json:"contents_changed"`
	Before       fileState  `json:"before"`
	After        *fileState `json:"after"`
	Message      string     `json:"message,omitempty"`
	// Workspace and its revision are set only with --workspace.
	Workspace      string `json:"workspace,omitempty"`
	RevisionSHA256 string `json:"revision_sha256,omitempty"`
}

// saveNotSent is a save refused before anything was sent to the game.
type saveNotSent struct {
	message string
	code    int
}

func (e *saveNotSent) Error() string { return e.message }

// saveMission saves the mission Eden has open in the state the status
// describes, and reports the three facts a save is confirmed by.
func saveMission(ctx context.Context, d drive.Driver, status client.Status) (saveReport, error) {
	mission, err := drive.Send[protocol.ActionRequest, protocol.EdenMissionReply](ctx, d, status, protocol.EdenMission,
		func(action protocol.Action) protocol.ActionRequest { return protocol.ActionRequest{Action: action} }, protocol.EdenSave)
	if err != nil {
		return saveReport{}, err
	}
	if mission.MissionDir == "" {
		return saveReport{}, &saveNotSent{"the mission Eden has open has never been saved, so it has no folder to save into, and saving it would open a dialog in the game. Nothing was sent. Open a mission from a folder first", exitFailed}
	}
	file := filepath.Join(mission.MissionDir, "mission.sqm")
	before, err := readFileState(file)
	if err != nil {
		return saveReport{}, &saveNotSent{fmt.Sprintf("could not read the mission file before saving, so a save could not be confirmed: %v. Nothing was sent. This command must run on the machine the game runs on", err), exitIncomplete}
	}
	// Pinned to the state the mission was read in: if Eden has opened
	// another mission since, nothing is sent.
	saved, err := drive.Send[protocol.ActionRequest, protocol.EdenSaveReply](ctx, d, status, protocol.EdenSave,
		func(action protocol.Action) protocol.ActionRequest { return protocol.ActionRequest{Action: action} })
	if err != nil {
		return saveReport{}, err
	}
	output := saveReport{MissionName: mission.MissionName, File: file, Before: before,
		GameReported: saved.SaveCountAfter == saved.SaveCountBefore+1}
	// A save by anyone else since the file was read would make the file
	// check below describe their save as well as this one.
	alone := saved.SaveCountBefore == mission.SaveCount
	for {
		after, err := readFileState(file)
		if err == nil {
			output.After = &after
			output.Rewritten = after.Modified != before.Modified || after.SizeBytes != before.SizeBytes || after.SHA256 != before.SHA256
			output.Changed = after.SHA256 != before.SHA256
		}
		if output.Rewritten || !output.GameReported || d.Deadline.Sub(d.Now()) <= time.Second {
			break
		}
		if err := d.Sleep(ctx, 250*time.Millisecond); err != nil {
			break
		}
	}
	// A save by someone else after this one would make the file read
	// above describe their revision.
	if output.GameReported && output.Rewritten && alone {
		again, err := drive.Send[protocol.ActionRequest, protocol.EdenMissionReply](ctx, d, status, protocol.EdenMission,
			func(action protocol.Action) protocol.ActionRequest { return protocol.ActionRequest{Action: action} })
		alone = err == nil && again.SaveCount == saved.SaveCountAfter
	}
	switch {
	case output.GameReported && output.Rewritten && !alone:
		output.Outcome = "indeterminate"
		output.Message = "The game reported this save. Another save completed, or the editor changed state, between this command's first and last reading of the file, so the file's contents cannot be credited to this save alone. Run save again."
	case output.GameReported && output.Rewritten:
		output.Outcome = "saved"
	case output.GameReported:
		output.Outcome = "indeterminate"
		output.Message = "The game reported a completed save and the mission file had not changed when this command stopped looking. Do not treat the mission as saved; read the file again before saving again."
	default:
		output.Outcome = "not_saved"
		output.Message = fmt.Sprintf("The game ran the save action and did not report a completed save: its count of completed saves was %d before the action and %d after it.", saved.SaveCountBefore, saved.SaveCountAfter)
	}
	return output, nil
}

type screenshotCommand struct {
	bridgeFlags
	used                       *bool
	profileDir, screenshotsDir *string
	cameraPosition, aimAt      *string
	cmd                        *ra.Cmd
}

func registerScreenshot(root *ra.Cmd, stdout io.Writer) screenshotCommand {
	cmd := newCommand("screenshot", "Capture the game's rendered frame to a PNG and confirm the file was written.", stdout)
	return screenshotCommand{
		cmd:  cmd,
		used: must(root.RegisterCmd(cmd)),
		profileDir: must(ra.NewString("profile-dir").SetOptional(true).SetFlagOnly(true).SetExcludes([]string{"screenshots-dir"}).
			SetUsage("The profile directory the game was launched with. Default: aarma's own.").Register(cmd)),
		screenshotsDir: must(ra.NewString("screenshots-dir").SetOptional(true).SetFlagOnly(true).
			SetUsage("The Screenshots folder itself, for a game running on the player's own profile.").Register(cmd)),
		cameraPosition: must(ra.NewString("camera-position-asl-m").SetOptional(true).SetFlagOnly(true).SetRequires([]string{"aim-at-asl-m"}).
			SetUsage("Alternate camera position [east,north,height] in meters above sea level. The player is warned before the view switches.").Register(cmd)),
		aimAt: must(ra.NewString("aim-at-asl-m").SetOptional(true).SetFlagOnly(true).SetRequires([]string{"camera-position-asl-m"}).
			SetUsage("Point at [east,north,height] in meters above sea level.").Register(cmd)),
		bridgeFlags: registerBridgeFlags(cmd, "screenshot", "20s"),
	}
}

var pngEnd = []byte{0, 0, 0, 0, 'I', 'E', 'N', 'D', 0xAE, 0x42, 0x60, 0x82}

// completePNG reports the size of a file that decodes as a PNG image and
// ends with a PNG's last chunk.
func completePNG(path string) (int64, bool) {
	body, err := os.ReadFile(path)
	if err != nil || !bytes.HasSuffix(body, pngEnd) {
		return 0, false
	}
	if _, err := png.Decode(bytes.NewReader(body)); err != nil {
		return 0, false
	}
	return int64(len(body)), true
}

func (c screenshotCommand) run(ctx context.Context, stdout, stderr io.Writer, deps Dependencies) int {
	alternate := c.cmd.Configured("camera-position-asl-m")
	if alternate {
		position, positionOK := protocol.CameraPoint(json.RawMessage(*c.cameraPosition))
		aim, aimOK := protocol.CameraPoint(json.RawMessage(*c.aimAt))
		if !positionOK || !aimOK {
			fmt.Fprintf(stderr, "%s screenshot: both camera flags need three finite coordinates, for example '[4000,3980,12]'\n", name)
			return exitUsage
		}
		if position == aim {
			fmt.Fprintf(stderr, "%s screenshot: the camera position and aim point must differ\n", name)
			return exitUsage
		}
		if timeout, err := time.ParseDuration(*c.timeout); err == nil && timeout < 2*time.Second {
			fmt.Fprintf(stderr, "%s screenshot: an alternate camera needs --timeout of at least 2s for the warning and capture\n", name)
			return exitUsage
		}
	}
	d, ok := c.driver(stderr, deps)
	if !ok {
		return exitUsage
	}
	profileDir := *c.profileDir
	var launched *launchRecord
	status, err := d.Status(ctx)
	if err != nil {
		return c.fail(stdout, stderr, err)
	}
	if profileDir == "" && *c.screenshotsDir == "" {
		launched, err = launchForPID(ctx, deps, status.PID)
		if err == nil && launched != nil {
			profileDir = launched.ReportDir
		} else if err == nil && deps.LogProfileDir != nil {
			profileDir, err = deps.LogProfileDir(false)
		} else if err == nil {
			var local string
			local, err = deps.appData()
			profileDir = gamelog.ProfilePath(local, false)
		}
		if err != nil {
			fmt.Fprintf(stderr, "%s screenshot: could not find aarma's profile directory: %v. Nothing was sent. Pass --profile-dir or --screenshots-dir\n", name, err)
			return exitIncomplete
		}
	}
	// The command picks the name, so it cannot match a file that was
	// already there and the caller cannot aim the engine at another path.
	fileName := fmt.Sprintf("%s-%s.png", d.Now().UTC().Format("20060102T150405Z"), strings.ToLower(deps.NewID()))
	request := func(action protocol.Action) protocol.ScreenshotRequest {
		return protocol.ScreenshotRequest{Action: action, FileName: `aarma\` + fileName}
	}
	var reply protocol.ScreenshotReply
	if alternate {
		reply, err = drive.Send[protocol.CameraScreenshotRequest, protocol.ScreenshotReply](ctx, d, status, protocol.CameraScreenshot,
			func(action protocol.Action) protocol.CameraScreenshotRequest {
				return protocol.CameraScreenshotRequest{ScreenshotRequest: request(action),
					CameraPositionASLM: json.RawMessage(*c.cameraPosition), AimAtASLM: json.RawMessage(*c.aimAt)}
			})
	} else {
		reply, err = drive.Send[protocol.ScreenshotRequest, protocol.ScreenshotReply](ctx, d, status, protocol.Screenshot, request)
	}
	if err != nil {
		return c.fail(stdout, stderr, err)
	}
	if !reply.Accepted {
		reason := reply.Message
		if reason == "" {
			reason = "the engine refused to take the screenshot"
		}
		fmt.Fprintf(stderr, "%s screenshot: %s. No file was written\n", name, reason)
		return exitFailed
	}
	path := filepath.Join(*c.screenshotsDir, "aarma", fileName)
	switch {
	case *c.screenshotsDir != "":
	case launched != nil && launched.Play && !launched.ManagedProfile:
		own, err := profileUserDir(deps, launched, reply.ProfileName)
		if err != nil {
			fmt.Fprintf(stderr, "%s screenshot: the engine accepted the screenshot, and the player's own profile it went to was not found: %v. Pass --screenshots-dir\n", name, err)
			return exitIndeterminate
		}
		path = filepath.Join(own, "Screenshots", "aarma", fileName)
	default:
		path = filepath.Join(profileDir, "Users", reply.ProfileName, "Screenshots", "aarma", fileName)
	}
	if absolute, err := filepath.Abs(path); err == nil {
		path = absolute
	}
	// The engine writes the file some frames after it accepts, so wait for
	// one that is whole and has stopped growing.
	var previous int64 = -1
	for {
		size, complete := completePNG(path)
		if complete && size == previous {
			printJSON(stdout, stderr, "screenshot", map[string]any{"outcome": "written", "file": path, "size_bytes": size, "mode": status.Mode})
			return 0
		}
		previous = -1
		if complete {
			previous = size
		}
		if d.Deadline.Sub(d.Now()) <= 250*time.Millisecond || d.Sleep(ctx, 250*time.Millisecond) != nil {
			break
		}
	}
	printJSON(stdout, stderr, "screenshot", map[string]any{"outcome": "indeterminate", "file": path,
		"message": "The engine accepted the screenshot and no complete PNG was at this path when the command stopped looking. The engine reports acceptance even when it then writes nothing, as it did with its window minimized. The file may still arrive; check the path, and check --profile-dir names the directory the game was launched with."})
	return exitIndeterminate
}

type previewCommand struct {
	bridgeFlags
	workspaceFlags
	cmd       *ra.Cmd
	used      *bool
	action    *string
	serial    *int
	requestID *string
}

func registerPreview(root *ra.Cmd, stdout io.Writer) previewCommand {
	cmd := newCommand("preview", "Start a single-player preview from Eden, or end one and return to Eden.", stdout)
	return previewCommand{
		cmd:  cmd,
		used: must(root.RegisterCmd(cmd)),
		action: must(ra.NewString("action").SetEnumConstraint([]string{"start", "end"}).
			SetUsage("start: from Eden, returns once the preview's mission clock runs. end: from a preview or its debriefing, returns once Eden is back.").Register(cmd)),
		serial: must(ra.NewInt("preview-serial").SetOptional(true).SetFlagOnly(true).SetDefault(0).SetMin(0, true).
			SetUsage("With end: end only the preview with this serial, as `preview start` printed it.").Register(cmd)),
		requestID: must(ra.NewString("request-id").SetOptional(true).SetFlagOnly(true).
			SetUsage("With end: end the preview only if the game says this request started it, as `preview start` printed it.").Register(cmd)),
		bridgeFlags: registerBridgeFlags(cmd, "preview", "90s"), workspaceFlags: registerWorkspaceFlags(cmd),
	}
}

func (c previewCommand) run(ctx context.Context, stdout, stderr io.Writer, deps Dependencies) int {
	d, ok := c.driver(stderr, deps)
	if !ok {
		return exitUsage
	}
	started := d.Now()
	output := map[string]any{"outcome": "completed"}
	finish := func(status client.Status, code int) int {
		output["mode"], output["pid"], output["editor_generation"] = status.Mode, status.PID, status.Generation.Session
		output["elapsed_ms"] = d.Now().Sub(started).Milliseconds()
		if !printJSON(stdout, stderr, "preview", output) {
			return exitIncomplete
		}
		return code
	}
	named := func(preview drive.Started) {
		output["preview_serial"], output["preview_request_id"], output["preview_origin"] = preview.Serial, preview.RequestID, preview.Origin
	}
	// A start that was acknowledged and not seen through still names its
	// preview, so the caller can end exactly that one later.
	failStart := func(preview drive.Started, err error) int {
		var unconfirmed *drive.Unconfirmed
		if !errors.As(err, &unconfirmed) || preview.Serial == 0 {
			return c.fail(stdout, stderr, err)
		}
		printJSON(stdout, stderr, "preview", map[string]any{"outcome": "indeterminate", "message": err.Error(),
			"preview_serial": preview.Serial, "preview_request_id": preview.RequestID})
		return exitIndeterminate
	}
	if *c.action == "end" && c.cmd.Configured("request-id") && *c.requestID == "" {
		// An empty ID would end whatever preview runs, which is what the
		// caller passed the flag to prevent.
		fmt.Fprintln(stderr, name+" preview: --request-id is empty. Pass the preview_request_id that `preview start` printed, or leave the flag out to end whatever preview is running")
		return exitUsage
	}
	if *c.action == "end" {
		status, err := d.PreviewEndOf(ctx, drive.Owned{Serial: *c.serial, RequestID: *c.requestID})
		if err != nil {
			return c.fail(stdout, stderr, err)
		}
		return finish(status, 0)
	}
	status, err := d.Status(ctx)
	if err != nil {
		return c.fail(stdout, stderr, err)
	}
	if *c.workspace == "" {
		status, preview, err := d.PreviewStartFrom(ctx, status)
		if err != nil {
			return failStart(preview, err)
		}
		named(preview)
		return finish(status, 0)
	}

	mission, guarded, err := c.hold(ctx, deps, d, status, true, protocol.PreviewStart)
	if err != nil {
		return c.fail(stdout, stderr, err)
	}
	defer mission.Close()
	status, preview, ran, err := previewOf(ctx, deps, mission, guarded, status)
	if err != nil {
		return failStart(preview, err)
	}
	named(preview)
	output["workspace"], output["revision_sha256"] = mission.Workspace, ran.RevisionSHA256
	output["revision_ran"] = ran.Ran
	if ran.Ran != revisionConfirmed {
		output["message"] = ran.Why + " The preview is running."
		return finish(status, exitFailed)
	}
	return finish(status, 0)
}

type waitCommand struct {
	bridgeFlags
	used     *bool
	lint     *bool
	script   *string
	interval *string
}

func registerWait(root *ra.Cmd, stdout io.Writer) waitCommand {
	cmd := newCommand("wait", "Run an SQF condition again and again until it returns true or the time runs out.", stdout)
	return waitCommand{
		used: must(root.RegisterCmd(cmd)),
		lint: registerScriptLint(cmd),
		script: must(ra.NewString("script").
			SetUsage("SQF condition returning a boolean. It runs many times, so it must change nothing, and once true it should stay true: a condition true for less than one interval can be missed. Use --script=- to read stdin.").Register(cmd)),
		interval: must(ra.NewString("interval").SetDefault("500ms").SetFlagOnly(true).
			SetUsage("Pause between runs of the condition, with units.").Register(cmd)),
		bridgeFlags: registerBridgeFlags(cmd, "wait", "60s"),
	}
}

func (c waitCommand) run(ctx context.Context, stdout, stderr io.Writer, deps Dependencies) int {
	interval, err := time.ParseDuration(*c.interval)
	if err != nil || interval < 50*time.Millisecond || interval > time.Minute {
		fmt.Fprintf(stderr, "%s wait: invalid --interval: it must be between 50ms and 1m\n", name)
		return exitUsage
	}
	script, err := readScript(*c.script, deps.Stdin)
	if err != nil {
		fmt.Fprintf(stderr, "%s wait: %q\n", name, err.Error())
		return exitUsage
	}
	d, ok := c.driver(stderr, deps)
	if !ok {
		return exitUsage
	}
	started := d.Now()
	if *c.lint {
		liveCtx, cancel := context.WithTimeout(ctx, d.Deadline.Sub(started))
		defer cancel()
		ctx = liveCtx
		if _, code := lintBeforeExec(ctx, stdout, stderr, "wait", deps.HEMTT, script, d.Now, d.Deadline); code != 0 {
			return code
		}
	}
	output := struct {
		Outcome     string  `json:"outcome"`
		Polls       int     `json:"polls"`
		Unanswered  int     `json:"polls_unanswered"`
		ElapsedMs   int64   `json:"elapsed_ms"`
		LastValue   *string `json:"last_value"`
		LastProblem string  `json:"last_problem,omitempty"`
		Message     string  `json:"message,omitempty"`
		ID          string  `json:"id,omitempty"`
	}{}
	finish := func(outcome, message string, code int) int {
		output.Outcome, output.Message = outcome, message
		output.ElapsedMs = d.Now().Sub(started).Milliseconds()
		if !printJSON(stdout, stderr, "wait", output) {
			return exitIncomplete
		}
		return code
	}
	for {
		limit := min(10*time.Second, d.Deadline.Sub(d.Now()))
		if limit < client.MinExecTimeout {
			break
		}
		reply, err := d.Bridge.Exec(ctx, client.Target{PID: d.PID, Timeout: limit}, script)
		var lost *client.Indeterminate
		switch {
		case errors.Is(err, client.ErrEncodedScriptSize):
			fmt.Fprintf(stderr, "%s wait: %q\n", name, err.Error())
			return exitUsage
		case errors.As(err, &lost):
			output.ID = lost.ID
			return finish("indeterminate", "A run of the condition reached the game and its result is not known: "+lost.Error(), exitIndeterminate)
		case err != nil:
			// Nothing reached the game: it is loading, busy or not there yet.
			output.Unanswered++
			output.LastProblem = err.Error()
		case reply.Outcome == protocol.Rejected:
			output.Unanswered++
			output.LastProblem = reply.Message
		default:
			output.Polls++
			output.LastValue = reply.Value
			switch held, kind := drive.Condition(reply); {
			case kind == drive.ConditionScriptFailed:
				output.ID = reply.ID
				return finish("condition_failed", fmt.Sprintf("The condition ended as %s with %d script errors, so it cannot be waited on. Run it with `aarma exec` to see them.", reply.Outcome, len(reply.Errors)), exitFailed)
			case kind == drive.ConditionNil:
				return finish("condition_failed", "The condition returned nil and must return a boolean. "+undefinedVariableNote, exitFailed)
			case kind == drive.ConditionNotBoolean && reply.SQFType == "BOOL":
				return finish("condition_failed", "The game's reply called the value a boolean, and it was neither true nor false.", exitFailed)
			case kind == drive.ConditionNotBoolean:
				return finish("condition_failed", fmt.Sprintf("The condition returned a value of type %s, not a boolean.", reply.SQFType), exitFailed)
			case held:
				return finish("held", "", 0)
			}
		}
		if d.Deadline.Sub(d.Now()) <= interval || d.Sleep(ctx, interval) != nil {
			break
		}
	}
	return finish("timed_out", "The condition did not return true before the time ran out.", exitFailed)
}
