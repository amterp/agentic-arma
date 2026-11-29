package cli

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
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
	"github.com/amterp/agentic-arma/internal/gamelog"
	"github.com/amterp/agentic-arma/internal/scenario"
	"github.com/amterp/agentic-arma/internal/workspace"
	"github.com/amterp/ra"
)

const (
	testFileMaxBytes   = 1 << 20
	testSaveLimit      = 20 * time.Second
	testPreviewLimit   = 90 * time.Second
	testVerdictSuffix  = ".verdict.json"
	testVerdictMaxRead = 16 << 20
)

type testCommand struct {
	used, validateOnly                               *bool
	file, workspace, workspaceRoot, verdict, profile *string
	pid                                              *int64
}

func registerTest(root *ra.Cmd, stdout io.Writer) testCommand {
	cmd := newCommand("test", "Run a scenario test: preview the workspace's mission, judge each named assertion, and write a verdict record.", stdout)
	return testCommand{
		used: must(root.RegisterCmd(cmd)),
		file: must(ra.NewString("test-file").SetUsage("The scenario test file. Keep it outside the workspace.").Register(cmd)),
		workspace: must(ra.NewString("workspace").SetFlagOnly(true).SetOptional(true).
			SetUsage("The workspace whose mission Eden has open. Default: the one the last launch opened.").Register(cmd)),
		workspaceRoot: workspaceRootFlag(cmd),
		verdict: must(ra.NewString("verdict").SetFlagOnly(true).SetOptional(true).
			SetUsage("Where to write the verdict record. Default: the test file's name with .verdict.json, in the current directory. Only a new file or an earlier verdict record is written over.").Register(cmd)),
		pid: must(ra.NewInt64("pid").SetOptional(true).SetFlagOnly(true).
			SetMin(1, true).SetMax(maxPID, true).SetUsage("Arma 3 process ID.").Register(cmd)),
		profile: must(ra.NewString("profile-dir").SetOptional(true).SetFlagOnly(true).
			SetUsage("The profile directory the game was launched with, for the log range. Default: the last launch's.").Register(cmd)),
		validateOnly: must(ra.NewBool("validate-only").SetFlagOnly(true).
			SetUsage("Check the test file and stop. The game is not touched and no verdict is written.").Register(cmd)),
	}
}

func (c testCommand) run(ctx context.Context, stdout, stderr io.Writer, deps Dependencies) int {
	refuse := func(format string, args ...any) int {
		fmt.Fprintf(stderr, "%s test: %s\n", name, fmt.Sprintf(format, args...))
		return exitUsage
	}
	body, err := readLimited(*c.file, testFileMaxBytes)
	if errors.Is(err, fs.ErrNotExist) {
		return refuse("there is no test file at %q", *c.file)
	}
	if err != nil {
		return refuse("could not read the test file: %v", err)
	}
	test, problems := scenario.Parse(body)
	if *c.validateOnly {
		if len(problems) > 0 {
			printProblems(stderr, *c.file, problems)
			return exitFailed
		}
		fmt.Fprintf(stdout, "valid: %d assertions, wall limit %v seconds\n", len(test.Assertions), test.WallLimitSeconds)
		return 0
	}

	verdictPath := *c.verdict
	if verdictPath == "" {
		base := filepath.Base(*c.file)
		verdictPath = strings.TrimSuffix(base, filepath.Ext(base)) + testVerdictSuffix
	}
	store, storeErr := workspaceStore(deps, *c.workspaceRoot)
	if why := refuseTestPaths(*c.file, verdictPath, store, storeErr == nil); why != "" {
		return refuse("%s. Nothing was run", why)
	}

	digest := sha256.Sum256(body)
	record := scenario.NewRecord(deps.NewID(), *c.file, deps.Clock.Now())
	record.TestFile.SHA256 = hex.EncodeToString(digest[:])
	if len(problems) == 0 {
		record.List(test)
	}
	// Before the game is touched, so a run that dies cannot leave an
	// earlier run's verdict at this path.
	record.Unfinished()
	if err := writeVerdict(verdictPath, record); err != nil {
		return refuse("the verdict file could not be written: %v. Nothing was run", err)
	}
	fmt.Fprintf(stdout, "run: %s\n", record.RunID)

	reason, revisionProblem := "", ""
	if len(problems) > 0 {
		printProblems(stderr, *c.file, problems)
		reason = fmt.Sprintf("the test file has %d problems, listed on stderr. `%s test --validate-only` lists them without running anything", len(problems), name)
	} else if storeErr != nil {
		reason = storeErr.Error()
	} else {
		reason, revisionProblem = c.lap(ctx, stderr, deps, store, test, &record)
	}
	record.Finish(deps.Clock.Now(), reason, revisionProblem)

	code := map[string]int{scenario.VerdictPass: 0, scenario.VerdictFail: exitFailed}[record.Verdict]
	if record.Verdict != scenario.VerdictPass && record.Verdict != scenario.VerdictFail {
		code = exitIncomplete
	}
	writeErr := stillOwnRecord(verdictPath, record.RunID)
	if writeErr == nil {
		writeErr = writeVerdict(verdictPath, record)
	}
	if writeErr != nil {
		fmt.Fprintf(stderr, "%s test: the verdict could not be written: %v. The file at %q is not this run's verdict; the summary below is the only record of the result\n", name, writeErr, verdictPath)
		// Without a record no result stands, whatever the assertions said.
		code = exitIncomplete
	}
	fmt.Fprintf(stdout, "verdict: %s\n", record.Verdict)
	if record.Reason != "" {
		fmt.Fprintf(stdout, "reason: %s\n", record.Reason)
	}
	fmt.Fprintf(stdout, "assertions: %d passed, %d failed, %d unjudged, %d not run\n", record.Counts[scenario.Pass],
		record.Counts[scenario.Fail], record.Counts[scenario.Unjudged], record.Counts[scenario.NotRun])
	for _, assertion := range record.Assertions {
		if assertion.Result == scenario.Fail || assertion.Result == scenario.Unjudged {
			fmt.Fprintf(stdout, "%s: %s: %s\n", assertion.Result, assertion.Name, assertion.Detail)
		}
	}
	if record.PreviewEnd != "" {
		fmt.Fprintf(stdout, "preview: %s\n", record.PreviewEnd)
	}
	if writeErr == nil {
		fmt.Fprintf(stdout, "verdict file: %s\n", verdictPath)
	}
	return code
}

// lap saves the workspace's mission, previews it, judges the test and ends
// the preview. It returns why the run stopped early, if it did, and why the
// record cannot name the bytes that ran, if it cannot.
func (c testCommand) lap(ctx context.Context, stderr io.Writer, deps Dependencies, store workspace.Store, test scenario.Test, record *scenario.Record) (reason, revisionProblem string) {
	workspaceName := *c.workspace
	if workspaceName == "" {
		if local, err := deps.appData(); err == nil {
			if launched, err := readLaunchRecord(local); err == nil && launched != nil {
				workspaceName = launched.Workspace
			}
		}
	}
	if workspaceName == "" {
		return "no workspace was named and the last launch did not open one. Pass --workspace. A test runs only on a workspace's copy of a mission, because it saves the mission first", ""
	}
	// Held to the end, so sync and checkpoint cannot change the files
	// under a running test.
	active, err := store.Active(ctx, workspaceName)
	if errors.Is(err, fs.ErrNotExist) {
		return fmt.Sprintf("there is no workspace named %s under the workspace root. `%s workspace list` names the ones there are", workspaceName, name), ""
	}
	if err != nil {
		return fmt.Sprintf("workspace %s could not be opened: %v", workspaceName, err), ""
	}
	defer active.Close()
	record.Mission = &scenario.MissionRecord{Workspace: active.Workspace, MissionPath: active.MissionPath}
	record.SecondsTaken = &scenario.SecondsTaken{}

	bridge := deps.Bridge
	if bridge.Dial == nil {
		bridge = client.NewLocal()
	}
	driver := func(limit time.Duration) drive.Driver {
		return drive.Driver{Bridge: bridge, PID: uint32(*c.pid), Sleep: deps.Clock.Sleep, Now: deps.Clock.Now,
			Deadline: deps.Clock.Now().Add(limit)}
	}
	took := func(since time.Time) float64 {
		return float64(deps.Clock.Now().Sub(since).Milliseconds()) / 1000
	}

	began := deps.Clock.Now()
	d := driver(testSaveLimit)
	editor, err := d.Status(ctx)
	if err != nil {
		return "the game's bridge did not answer: " + err.Error(), ""
	}
	if editor.Mode != protocol.Eden {
		return fmt.Sprintf("the game is in %q; a test starts from the editor. Nothing was saved or started", editor.Mode), ""
	}
	mission, err := drive.Send[protocol.ActionRequest, protocol.EdenMissionReply](ctx, d, editor, protocol.EdenMission,
		func(action protocol.Action) protocol.ActionRequest { return protocol.ActionRequest{Action: action} },
		protocol.EdenSave, protocol.PreviewStart, protocol.PreviewState, protocol.MissionEnd, protocol.DebriefingClose)
	if err != nil {
		return "the mission Eden has open could not be read: " + err.Error() + ". Nothing was saved or started", ""
	}
	if !active.IsFolder(mission.MissionDir) {
		return fmt.Sprintf("Eden has another mission folder open (%s), not the mission of workspace %s. Nothing was saved or started. Open the workspace with `%s launch --workspace %s`", mission.MissionDir, active.Workspace, name, active.Workspace), ""
	}
	changed, err := saveForTest(ctx, d, editor, mission)
	record.SecondsTaken.Save = took(began)
	if err != nil {
		return "the mission was not confirmed saved, so there is no revision to test: " + err.Error() + ". No preview was started", ""
	}
	record.Mission.SaveChangedContents = &changed
	revision, err := active.Revision(ctx)
	if err != nil {
		return "the saved mission's files could not be digested: " + err.Error() + ". No preview was started", ""
	}
	record.Mission.RevisionSHA256 = revision

	began = deps.Clock.Now()
	preview, owned, err := driver(testPreviewLimit).PreviewStartOwned(ctx, editor)
	record.SecondsTaken.PreviewStart = took(began)
	var lostStart *client.Indeterminate
	switch {
	case errors.As(err, &lostStart):
		// Without the reply there is no serial, so nothing this run may end.
		reason = "the request to start a preview reached the game and its reply was lost: " + err.Error()
		record.PreviewEnd = "not attempted: a preview may be running that this run cannot identify as its own"
		fmt.Fprintf(stderr, "%s test: a preview may have started and was left alone. Check `%s status` and end it with `%s preview end` before the next command\n", name, name, name)
	case err != nil:
		reason = "the preview did not start: " + err.Error()
	default:
		reason = c.judge(ctx, deps, bridge, preview, test, record)
	}

	if owned.Acknowledged {
		// An interrupted run still ends its preview.
		began = deps.Clock.Now()
		_, err := driver(testPreviewLimit).PreviewEndOwned(context.WithoutCancel(ctx), owned)
		record.SecondsTaken.PreviewEnd = took(began)
		switch {
		case err == nil:
			record.PreviewEnd = "ended; the game is back in the editor"
		case errors.Is(err, drive.ErrNotOwnPreview):
			record.PreviewEnd = "not ended: " + err.Error()
		default:
			record.PreviewEnd = "not confirmed ended: " + err.Error()
		}
		if err != nil {
			fmt.Fprintf(stderr, "%s test: the preview this run started was %s. Check `%s status` before the next command\n", name, record.PreviewEnd, name)
		}
	}

	after, err := active.Revision(context.WithoutCancel(ctx))
	switch {
	case err != nil:
		revisionProblem = "the mission's files could not be digested when the run ended (" + err.Error() + "), so the record cannot say they stayed as tested"
	case after != revision:
		record.Mission.RevisionSHA256AtEnd = after
		revisionProblem = "the mission's files changed during the run, so no result can be tied to one revision"
	default:
		record.Mission.RevisionSHA256AtEnd = after
	}
	return reason, revisionProblem
}

// judge reads what identifies the run (the game's version, where its log
// stands) and judges the assertions in the preview.
func (c testCommand) judge(ctx context.Context, deps Dependencies, bridge client.Client, preview client.Status, test scenario.Test, record *scenario.Record) string {
	pin := client.PinOf(preview)
	if reply, err := bridge.Exec(ctx, client.Target{PID: pin.PID, Timeout: 10 * time.Second, Pin: &pin}, client.ProductVersionScript); err == nil && reply.Value != nil {
		record.GameVersion = strings.Trim(*reply.Value, `"`)
	}

	// The log is evidence. Without it the assertions are judged all the same.
	record.Log = &scenario.LogRecord{}
	logEnd := func() (string, *int64) { return "", nil }
	profileDir, _, _, err := resolveProfileDir(deps, *c.profile, false)
	if err == nil {
		_, _, err = gamelog.End(profileDir)
	}
	if err != nil {
		record.Log.Unavailable = err.Error()
	} else {
		logEnd = func() (string, *int64) {
			file, size, err := gamelog.End(profileDir)
			if err != nil {
				return "", nil
			}
			return file, &size
		}
		record.Log.ProfileDir = profileDir
		record.Log.File, record.Log.StartByte = logEnd()
	}

	began := deps.Clock.Now()
	reason := scenario.Judge(ctx, test, scenario.Judging{
		Bridge: bridge, Preview: pin, Sleep: deps.Clock.Sleep, Now: deps.Clock.Now,
		LogEndByte: func() *int64 { _, size := logEnd(); return size },
	}, record)
	record.SecondsTaken.Judging = float64(deps.Clock.Now().Sub(began).Milliseconds()) / 1000
	if file, size := logEnd(); size != nil {
		record.Log.EndByte = size
		if file != record.Log.File {
			record.Log.EndFile = file
		}
	}
	if reason == "" && record.Judging != nil {
		reason = record.Judging.EndedEarly
	}
	return reason
}

// saveForTest saves the mission Eden has open and confirms, as `aarma save`
// does, that the game reported this save, that the mission file was
// rewritten, and that no other save came between. It reports whether the
// file's contents changed.
func saveForTest(ctx context.Context, d drive.Driver, editor client.Status, mission protocol.EdenMissionReply) (changed bool, err error) {
	plain := func(action protocol.Action) protocol.ActionRequest { return protocol.ActionRequest{Action: action} }
	file := filepath.Join(mission.MissionDir, "mission.sqm")
	before, err := readFileState(file)
	if err != nil {
		return false, fmt.Errorf("the mission file could not be read before saving (%v), and nothing was sent", err)
	}
	saved, err := drive.Send[protocol.ActionRequest, protocol.EdenSaveReply](ctx, d, editor, protocol.EdenSave, plain)
	if err != nil {
		return false, err
	}
	if saved.SaveCountAfter != saved.SaveCountBefore+1 {
		return false, errors.New("the game ran the save action and did not report a completed save")
	}
	rewritten := false
	for {
		if after, err := readFileState(file); err == nil {
			rewritten = after.Modified != before.Modified || after.SizeBytes != before.SizeBytes || after.SHA256 != before.SHA256
			changed = after.SHA256 != before.SHA256
		}
		if rewritten || d.Deadline.Sub(d.Now()) <= time.Second || d.Sleep(ctx, 250*time.Millisecond) != nil {
			break
		}
	}
	if !rewritten {
		return false, errors.New("the game reported a completed save and the mission file had not changed when this command stopped looking")
	}
	again, err := drive.Send[protocol.ActionRequest, protocol.EdenMissionReply](ctx, d, editor, protocol.EdenMission, plain)
	if err != nil || saved.SaveCountBefore != mission.SaveCount || again.SaveCount != saved.SaveCountAfter {
		return false, errors.New("another save completed, or the editor changed state, while this one was being confirmed, so the file cannot be credited to this save")
	}
	return changed, nil
}

// refuseTestPaths says why the test file or the verdict path may not be
// used, before anything is written: a verdict may replace only an earlier
// verdict, and neither file may sit in a workspace, whose digest covers
// every file of the mission.
func refuseTestPaths(testPath, verdictPath string, store workspace.Store, haveStore bool) string {
	if haveStore {
		for _, path := range []struct{ what, path string }{{"the test file", testPath}, {"the verdict path", verdictPath}} {
			if inside, err := store.Contains(path.path); err != nil {
				return fmt.Sprintf("%s %q could not be resolved: %v", path.what, path.path, err)
			} else if inside {
				return fmt.Sprintf("%s %q is inside the workspace root. A mission's revision covers every file in its folder, so tests and verdicts are kept outside it", path.what, path.path)
			}
		}
	}
	existing, err := os.Lstat(verdictPath)
	if errors.Is(err, fs.ErrNotExist) {
		return ""
	}
	if err != nil {
		return fmt.Sprintf("the verdict path %q could not be examined: %v", verdictPath, err)
	}
	if test, err := os.Stat(testPath); err == nil && os.SameFile(test, existing) {
		return fmt.Sprintf("the verdict path %q is the test file", verdictPath)
	}
	not := fmt.Sprintf("the verdict path %q holds a file that is not a verdict record, and it is left alone. Choose another --verdict path", verdictPath)
	if !existing.Mode().IsRegular() {
		return not
	}
	body, err := readLimited(verdictPath, testVerdictMaxRead)
	var earlier struct {
		RecordVersion int    `json:"record_version"`
		RunID         string `json:"run_id"`
		Verdict       string `json:"verdict"`
	}
	if err != nil || json.Unmarshal(body, &earlier) != nil || earlier.RecordVersion < 1 || earlier.RunID == "" || earlier.Verdict == "" {
		return not
	}
	return ""
}

// stillOwnRecord checks, before the final record replaces it, that the
// verdict path still holds the record this run wrote first. Something put
// there during the run (another run's record, a file someone copied in) is
// left alone.
func stillOwnRecord(path, runID string) error {
	body, err := readLimited(path, testVerdictMaxRead)
	if err != nil {
		return err
	}
	var current struct {
		RunID string `json:"run_id"`
	}
	if json.Unmarshal(body, &current) != nil || current.RunID != runID {
		return errors.New("the file there was replaced during the run and is left alone")
	}
	return nil
}

// writeVerdict replaces the verdict file in one step, so a reader never
// sees half a record.
func writeVerdict(path string, record scenario.Record) error {
	body, err := json.MarshalIndent(record, "", "  ")
	if err != nil {
		return err
	}
	temporary := path + ".tmp-" + record.RunID
	file, err := os.OpenFile(temporary, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return err
	}
	_, err = file.Write(append(body, '\n'))
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		_ = os.Remove(temporary)
		return err
	}
	if err := os.Rename(temporary, path); err != nil {
		_ = os.Remove(temporary)
		return err
	}
	return nil
}

func readLimited(path string, limitBytes int64) ([]byte, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	body, err := io.ReadAll(io.LimitReader(file, limitBytes+1))
	if err != nil {
		return nil, err
	}
	if int64(len(body)) > limitBytes {
		return nil, fmt.Errorf("%q is larger than %d bytes", path, limitBytes)
	}
	return body, nil
}

func printProblems(stderr io.Writer, file string, problems []scenario.Problem) {
	for _, problem := range problems {
		fmt.Fprintf(stderr, "%s test: %s: %s\n", name, file, problem)
	}
}
