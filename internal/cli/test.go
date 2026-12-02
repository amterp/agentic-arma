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
	"slices"
	"strings"
	"time"

	"github.com/amterp/agentic-arma/internal/bridge/client"
	"github.com/amterp/agentic-arma/internal/bridge/drive"
	"github.com/amterp/agentic-arma/internal/bridge/protocol"
	"github.com/amterp/agentic-arma/internal/check"
	"github.com/amterp/agentic-arma/internal/gamelog"
	"github.com/amterp/agentic-arma/internal/playthrough"
	"github.com/amterp/agentic-arma/internal/scenario"
	"github.com/amterp/agentic-arma/internal/workspace"
	"github.com/amterp/ra"
)

const (
	testFileMaxBytes  = 1 << 20
	testSaveLimit     = 20 * time.Second
	testPreviewLimit  = 90 * time.Second
	testVerdictSuffix = ".verdict.json"
	// testEndingLimit bounds one question about how the mission ended,
	// with its wait for a game that is between states.
	testEndingLimit    = 10 * time.Second
	testEndingPoll     = 250 * time.Millisecond
	testVerdictMaxRead = 16 << 20
)

type testCommand struct {
	used, validateOnly, lint                         *bool
	file, workspace, workspaceRoot, verdict, profile *string
	pid                                              *int64
}

func registerTest(root *ra.Cmd, stdout io.Writer) testCommand {
	cmd := newCommand("test", "Run a scenario test: preview the workspace's mission, judge each named assertion, and write a verdict record.", stdout)
	return testCommand{
		used: must(root.RegisterCmd(cmd)),
		file: must(ra.NewString("test-file").SetUsage("The scenario test file. Keep it outside the workspace.").Register(cmd)),
		workspace: must(ra.NewString("workspace").SetFlagOnly(true).SetOptional(true).
			SetUsage("The workspace whose mission Eden has open. Default: the one the selected game opened at launch.").Register(cmd)),
		workspaceRoot: workspaceRootFlag(cmd),
		verdict: must(ra.NewString("verdict").SetFlagOnly(true).SetOptional(true).
			SetUsage("Where to write the verdict record. Default: the test file's name with .verdict.json, in the current directory. Only a new file or an earlier verdict record is written over.").Register(cmd)),
		pid: must(ra.NewInt64("pid").SetOptional(true).SetFlagOnly(true).
			SetMin(1, true).SetMax(maxPID, true).SetUsage("Arma 3 process ID.").Register(cmd)),
		profile: must(ra.NewString("profile-dir").SetOptional(true).SetFlagOnly(true).
			SetUsage("The profile directory the game was launched with, for the log range.").Register(cmd)),
		validateOnly: must(ra.NewBool("validate-only").SetFlagOnly(true).
			SetUsage("Check the test file and stop. The game is not touched and no verdict is written.").Register(cmd)),
		lint: must(ra.NewBool("lint").SetFlagOnly(true).
			SetUsage("Also check the setup and every condition for undefined local variables with HEMTT, before the game is touched.").Register(cmd)),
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
	parsed := len(problems) == 0
	lintFailure, linted := "", 0
	lint := func() {
		if !*c.lint || !parsed {
			return
		}
		fmt.Fprintln(stderr, "HEMTT may download its own reference data.")
		var err error
		if problems, linted, err = lintTest(ctx, deps.HEMTT, test); err != nil {
			lintFailure = "--lint could not check the test file's scripts, so they are not known to be clean: " + err.Error()
		}
	}
	if *c.validateOnly {
		lint()
		switch {
		case len(problems) > 0:
			printProblems(stderr, *c.file, problems)
			return exitFailed
		case lintFailure != "":
			fmt.Fprintf(stderr, "%s test: %s\n", name, lintFailure)
			return exitIncomplete
		}
		fmt.Fprintf(stdout, "valid: %d assertions, wall limit %v seconds\n", len(test.Assertions), test.WallLimitSeconds)
		if *c.lint {
			fmt.Fprintf(stdout, "lint: no undefined local variables in %d scripts. Global variables are not checked.\n", linted)
		}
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
	if parsed {
		record.List(test)
	}
	// Before the game is touched, so a run that dies cannot leave an
	// earlier run's verdict at this path.
	record.Unfinished()
	if err := writeVerdict(verdictPath, record); err != nil {
		return refuse("the verdict file could not be written: %v. Nothing was run", err)
	}
	fmt.Fprintf(stdout, "run: %s\n", record.RunID)

	// After the first record: HEMTT can take long, and a run killed
	// meanwhile must not leave an earlier verdict standing.
	lint()
	reason, revisionProblem := "", ""
	if len(problems) > 0 {
		printProblems(stderr, *c.file, problems)
		listing := "--validate-only"
		if *c.lint {
			listing += " --lint"
		}
		reason = fmt.Sprintf("the test file has %d problems, listed on stderr. `%s test %s` lists them without running anything", len(problems), name, listing)
	} else if lintFailure != "" {
		reason = lintFailure + ". Nothing was run"
	} else if storeErr != nil {
		reason = storeErr.Error()
	} else {
		reason, revisionProblem = c.lap(ctx, stderr, deps, test, &record)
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
		switch {
		case assertion.Result == scenario.Fail || assertion.Result == scenario.Unjudged:
			fmt.Fprintf(stdout, "%s: %s: %s\n", assertion.Result, assertion.Name, assertion.Detail)
		case slices.Contains(assertion.SetAsideAnswers, true):
			fmt.Fprintf(stdout, "passed with a true answer set aside: %s: %s\n", assertion.Name, assertion.Detail)
		}
	}
	if ending := record.Ending; ending != nil {
		fmt.Fprintf(stdout, "ending: %s\n", describeEnding(*ending))
	}
	if record.PreviewEnd != "" {
		fmt.Fprintf(stdout, "preview: %s\n", record.PreviewEnd)
	}
	if recording := record.Playthrough; recording != nil && recording.ID != "" {
		fmt.Fprintf(stdout, "playthrough: the game recorded the preview. Read: %s playthrough show %s\n", name, recording.ID)
	}
	if record.Log != nil && record.Log.ScriptErrors != nil {
		logged, read := record.Log.ScriptErrors, fmt.Sprintf("%s log --errors --profile-dir '%s' --file '%s' --from-byte %d", name, record.Log.ProfileDir, record.Log.File, *record.Log.StartByte)
		switch {
		case !logged.Complete:
			fmt.Fprintf(stdout, "log: the game's log was not read whole for script errors (%s). Script errors found in what was read: %d. The verdict does not count them. Read: %s\n", logged.IncompleteReason, logged.Count, read)
		case logged.Count > 0:
			fmt.Fprintf(stdout, "log: script errors the game logged during the run: %d. The verdict does not count them, and an error in init.sqf, spawned code or an event handler shows only here. Read: %s\n", logged.Count, read)
		}
	}
	if writeErr == nil {
		fmt.Fprintf(stdout, "verdict file: %s\n", verdictPath)
	}
	// Every run adds a recording, so every run also clears old ones of its
	// own kind, and a person's playthroughs keep their room in the store.
	if local, err := deps.appData(); err == nil {
		if store, err := playthrough.OpenStore(local); err == nil {
			reportRemoved(stderr, store.PruneTestRecordings(deps.Clock.Now()))
		}
	}
	return code
}

// recentPlaythroughs bounds the search for a run's recording, which is among
// the newest: the run has just made it.
const recentPlaythroughs = 50

// playthroughOf finds the recording the game made of the preview a request
// started, by the request and the game process its first line names.
func playthroughOf(deps Dependencies, requestID, process string) *scenario.PlaythroughRecord {
	missing := func(why string) *scenario.PlaythroughRecord {
		return &scenario.PlaythroughRecord{Status: "not_found", Detail: why}
	}
	local, err := deps.appData()
	if err != nil {
		return missing("Local AppData could not be located: " + err.Error())
	}
	store, err := playthrough.OpenStore(local)
	if err != nil {
		return missing(err.Error())
	}
	entries, err := store.Entries()
	if err != nil {
		return missing("the playthrough directory could not be read: " + err.Error())
	}
	for _, entry := range entries[:min(len(entries), recentPlaythroughs)] {
		header, open, err := store.Header(entry.ID)
		if err == nil && open.PreviewRequestID == requestID && header.Generation == process {
			return &scenario.PlaythroughRecord{ID: entry.ID}
		}
	}
	return missing("the game made no recording that names this run's preview. `" + name + " playthrough list` shows whether the playthrough directory has room")
}

// lap saves the workspace's mission, previews it, judges the test and ends
// the preview. It returns why the run stopped early, if it did, and why the
// record cannot name the bytes that ran, if it cannot.
func (c testCommand) lap(ctx context.Context, stderr io.Writer, deps Dependencies, test scenario.Test, record *scenario.Record) (reason, revisionProblem string) {
	workspaceName := *c.workspace
	if workspaceName == "" && deps.selection == nil {
		if local, err := deps.appData(); err == nil {
			if launched, err := readLaunchRecord(local); err == nil && launched != nil {
				workspaceName = launched.Workspace
			}
		}
	}
	if workspaceName == "" && deps.selection == nil {
		return "no workspace was named and the last launch did not open one. Pass --workspace. A test runs only on a workspace's copy of a mission, because it saves the mission first", ""
	}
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
	if workspaceName == "" {
		launched, err := launchForPID(ctx, deps, editor.PID)
		if err != nil {
			return "could not find the selected game's launch record: " + err.Error(), ""
		}
		if launched == nil || launched.Workspace == "" {
			return "the selected game's launch did not name a workspace. Pass --workspace", ""
		}
		workspaceName = launched.Workspace
	}
	// The workspace stays locked to the end of the run, so no other
	// command can stage or select a copy under a running test. The driver
	// this returns has the addon refuse a write once Eden has loaded
	// anything else.
	flags := workspaceFlags{workspace: &workspaceName, root: c.workspaceRoot}
	mission, guarded, err := flags.hold(ctx, deps, d, editor, false,
		protocol.EdenSave, protocol.PreviewStart, protocol.PreviewState, protocol.PreviewOrigin, protocol.MissionEnd, protocol.DebriefingClose, protocol.MissionEnding)
	if errors.Is(err, fs.ErrNotExist) {
		return fmt.Sprintf("there is no workspace named %s under the workspace root. `%s workspace list` names the ones there are", workspaceName, name), ""
	}
	if err != nil {
		return fmt.Sprintf("workspace %s's mission is not confirmed open in Eden, so nothing was saved or started: %v", workspaceName, err), ""
	}
	defer mission.Close()
	record.Mission = &scenario.MissionRecord{Workspace: mission.Workspace, MissionPath: mission.MissionPath}
	record.SecondsTaken = &scenario.SecondsTaken{}

	save, err := saveMission(ctx, guarded, editor)
	record.SecondsTaken.Save = took(began)
	notSaved := "the mission was not confirmed saved, so there is no revision to test, and no preview was started. "
	if err != nil {
		return notSaved + "The save: " + err.Error(), ""
	}
	if save.Outcome != "saved" {
		return notSaved + save.Message, ""
	}
	record.Mission.SaveChangedContents = &save.Changed

	// What Eden holds now is what the preview will run. It must be what the
	// save wrote, and the start is refused by the addon if that changes.
	began = deps.Clock.Now()
	previewDriver := driver(testPreviewLimit)
	state, err := previewDriver.EditorState(ctx, editor)
	switch {
	case err != nil:
		return "the editor's state could not be read after the save: " + err.Error() + ". No preview was started", ""
	case !sameMission(state.MissionDir, mission.MissionPath) || state.LoadSerial != mission.state.LoadSerial:
		return "Eden loaded a mission after this run's save. No preview was started. Run the test again", ""
	case state.ChangeSerial != state.CleanSerial:
		return "the mission was changed in Eden after this run's save, and no file holds that change. No preview was started. Run the test again", ""
	}
	saved := held{mission.ActiveMission, state}
	if saved.RevisionSHA256, err = mission.Revision(ctx); err != nil {
		return "the mission's files could not be digested after the save: " + err.Error() + ". No preview was started", ""
	}
	// The log range opens before the preview starts, so it holds what
	// init.sqf logs.
	logEnd := c.openLog(ctx, deps, editor.PID, record)
	defer func() { closeLog(context.WithoutCancel(ctx), deps, record.Log, logEnd) }()
	preview, started, ran, err := previewOf(ctx, deps, saved, previewDriver.Expecting(state), editor)
	record.SecondsTaken.PreviewStart = took(began)
	if err != nil {
		// No preview is known to have run anything.
		ran.Ran, ran.Why = "", ""
	}
	record.Mission.RevisionSHA256, record.Mission.RevisionRan, record.Mission.RevisionRanDetail = ran.RevisionSHA256, ran.Ran, ran.Why
	var lostStart *client.Indeterminate
	switch {
	case errors.As(err, &lostStart):
		// Without the reply there is no serial, so nothing this run may end.
		reason = "the request to start a preview reached the game and its reply was lost: " + err.Error()
		record.PreviewEnd = "not attempted: a preview may be running that this run cannot identify as its own"
		fmt.Fprintf(stderr, "%s test: a preview may have started and was left alone. Check `%s status` and end it with `%s preview end` before the next command\n", name, name, name)
	case err != nil:
		reason = "the preview did not start: " + err.Error()
	case started.Origin != drive.OriginConfirmed:
		// Setup and judging change the preview, so they run only in one
		// the addon says this run's request started.
		reason = "the addon in the game did not say that this run's request started the preview, so nothing was set up or judged"
	default:
		record.PreviewOrigin = started.Origin
		owned := drive.Owned{Serial: started.Serial, RequestID: started.RequestID, Process: editor.Generation.Process}
		ending := func(ctx context.Context, settle bool) (drive.Ending, error) {
			asking := driver(testEndingLimit)
			asking.PID = editor.PID
			return endingOf(ctx, asking, owned, settle)
		}
		reason = c.judge(ctx, deps, bridge, preview, test, record, logEnd, ending)
	}

	if started.Serial != 0 {
		// An interrupted run still ends its preview. Only the process the
		// preview was started in is asked, and only for that preview.
		began = deps.Clock.Now()
		ending := driver(testPreviewLimit)
		ending.PID = editor.PID
		_, err := ending.PreviewEndOf(context.WithoutCancel(ctx), drive.Owned{Serial: started.Serial, RequestID: started.RequestID, Process: editor.Generation.Process})
		record.SecondsTaken.PreviewEnd = took(began)
		var wrongState *drive.WrongState
		var other *drive.OtherPreview
		var replaced *drive.OtherProcess
		switch {
		case err == nil:
			record.PreviewEnd = "ended; the game is back in the editor"
		case errors.As(err, &wrongState) && wrongState.Mode == protocol.Eden:
			record.PreviewEnd, err = "nothing to end; the game is in the editor", nil
		case errors.As(err, &other), errors.As(err, &replaced), errors.As(err, new(*drive.NotOwnPreview)):
			record.PreviewEnd = "not ended: " + err.Error()
		default:
			record.PreviewEnd = "not confirmed ended: " + err.Error()
		}
		if err != nil {
			fmt.Fprintf(stderr, "%s test: the preview this run started was %s. Check `%s status` before the next command\n", name, record.PreviewEnd, name)
		}
	}

	if started.Serial != 0 {
		record.Playthrough = playthroughOf(deps, started.RequestID, editor.Generation.Process)
	}

	after, err := mission.Revision(context.WithoutCancel(ctx))
	record.Mission.RevisionSHA256AtEnd = after
	unconfirmed := func(why string) {
		record.Mission.RevisionRan, record.Mission.RevisionRanDetail = "unknown", why
	}
	switch {
	case ran.Ran == "":
		// No preview started; the run's reason says why.
	case ran.Ran != revisionConfirmed:
		revisionProblem = "which revision the preview ran is not confirmed (" + ran.Ran + "), so no result can be tied to the mission's files. " + ran.Why
	case err != nil:
		unconfirmed("The mission's files could not be digested when the run ended: " + err.Error())
		revisionProblem = "the mission's files could not be digested when the run ended (" + err.Error() + "), so the record cannot say they stayed as tested"
	case after != ran.RevisionSHA256:
		// A file the game first read during the run may be the changed one.
		unconfirmed("The mission's files changed during the run.")
		revisionProblem = "the mission's files changed during the run, so no result can be tied to one revision"
	}
	return reason, revisionProblem
}

// describeEnding is the summary line for how the mission ended. The
// ending's name is game text, so it is repeated only when it is a plain name.
func describeEnding(ending scenario.EndingRecord) string {
	if ending.MissionEnded != scenario.Yes {
		return ending.Detail
	}
	name := "a name that is not a plain ending name (see ending.name in the verdict file)"
	if scenario.PlainEndingName(ending.Name.Value) {
		name = ending.Name.Value
	}
	text := fmt.Sprintf("the mission ended as %s (%s)", name, ending.Outcome)
	if ending.AtSimSeconds != nil {
		text += fmt.Sprintf(" at %g sim seconds", *ending.AtSimSeconds)
	}
	return text + "; debriefing: " + ending.Debriefing
}

// logPosition is the game's newest report and its size now, or no size when
// the log cannot be found.
type logPosition func() (file string, sizeBytes *int64)

// openLog starts the record's log range at the end of the game's log. The
// log is evidence: without it the run goes on all the same.
func (c testCommand) openLog(ctx context.Context, deps Dependencies, pid uint32, record *scenario.Record) logPosition {
	record.Log = &scenario.LogRecord{}
	profileDir := *c.profile
	var err error
	if profileDir == "" {
		if deps.selection != nil && deps.selection.pid() != 0 {
			var launch *launchRecord
			launch, err = launchForPID(ctx, deps, pid)
			if launch != nil {
				profileDir = launch.ReportDir
			} else if err == nil {
				err = fmt.Errorf("no launch record for pid %d. Use --profile-dir", pid)
			}
		} else {
			profileDir, _, _, err = resolveProfileDir(deps, "", false)
		}
	}
	if err == nil {
		_, _, err = gamelog.End(profileDir)
	}
	if err != nil {
		record.Log.Unavailable = err.Error()
		return func() (string, *int64) { return "", nil }
	}
	logEnd := func() (string, *int64) {
		file, size, err := gamelog.End(profileDir)
		if err != nil {
			return "", nil
		}
		return file, &size
	}
	record.Log.ProfileDir = profileDir
	record.Log.File, record.Log.StartByte = logEnd()
	return logEnd
}

const (
	logPageEntries = 100
	// logSettleLimit is how long closeLog waits for the game to finish an
	// error it is in the middle of writing.
	logSettleLimit = 2 * time.Second
	logSettlePoll  = 250 * time.Millisecond
)

// closeLog reads the range for script errors and ends it where the reading
// stopped, so the errors recorded are the errors in the range. It reads no
// further than the page that reaches the report's size at the first read,
// plus the entry being written there: a preview left running can log faster than a reader reads.
func closeLog(ctx context.Context, deps Dependencies, log *scenario.LogRecord, logEnd logPosition) {
	if log.StartByte == nil {
		return
	}
	if file, _ := logEnd(); file != "" && file != log.File {
		log.EndFile = file
	}
	// The size of the report at the first read, which is where paging stops.
	var sizeBytes *int64
	found := &scenario.LogErrors{Entries: []scenario.LogEntry{}}
	log.ScriptErrors = found
	from, omittedBytes := *log.StartByte, int64(0)
	var waited time.Duration
	for {
		var page gamelog.Page
		err := gamelog.Read(ctx, gamelog.Options{ProfileDir: log.ProfileDir, FileName: log.File, Errors: true,
			FromByte: &from, Limit: logPageEntries}, nil, func(read gamelog.Page) error { page = read; return nil })
		if err != nil {
			log.EndByte = &from
			found.IncompleteReason = fmt.Sprintf("the report could not be read from byte %d: %v", from, err)
			return
		}
		for _, entry := range page.Entries {
			found.Add(entry.StartByte, entry.EndByte, entry.Text)
		}
		omittedBytes += page.OmittedBytes
		if sizeBytes == nil {
			sizeBytes = &page.SizeBytes
		}
		stuck := page.More && page.NextByte == from
		if page.More && !stuck && page.NextByte < *sizeBytes {
			from = page.NextByte
			continue
		}
		if page.Pending && waited < logSettleLimit && deps.Clock.Sleep(ctx, logSettlePoll) == nil {
			from, waited = page.NextByte, waited+logSettlePoll
			continue
		}
		log.EndByte = &page.NextByte
		switch {
		case stuck:
			found.IncompleteReason = fmt.Sprintf("the reader could not get past byte %d of the report", from)
		case page.Pending:
			found.IncompleteReason = fmt.Sprintf("the game was still writing an entry at byte %d", page.NextByte)
		case omittedBytes > 0:
			found.IncompleteReason = fmt.Sprintf("%d bytes of lines too long to read were skipped", omittedBytes)
		case log.EndFile != "":
			found.IncompleteReason = fmt.Sprintf("the game moved on to another report, %s, which was not read", log.EndFile)
		}
		found.Complete = found.IncompleteReason == ""
		return
	}
}

// judge reads the game's version and judges the assertions in the preview.
func (c testCommand) judge(ctx context.Context, deps Dependencies, bridge client.Client, preview client.Status, test scenario.Test, record *scenario.Record, logEnd logPosition,
	ending func(context.Context, bool) (drive.Ending, error)) string {
	pin := client.PinOf(preview)
	if reply, err := bridge.Exec(ctx, client.Target{PID: pin.PID, Timeout: 10 * time.Second, Pin: &pin}, client.ProductVersionScript); err == nil && reply.Value != nil {
		record.GameVersion = strings.Trim(*reply.Value, `"`)
	}

	began := deps.Clock.Now()
	reason := scenario.Judge(ctx, test, scenario.Judging{
		Bridge: bridge, Preview: pin, Sleep: deps.Clock.Sleep, Now: deps.Clock.Now,
		LogEndByte: func() *int64 { _, size := logEnd(); return size },
		Ending:     ending,
	}, record)
	record.SecondsTaken.Judging = float64(deps.Clock.Now().Sub(began).Milliseconds()) / 1000
	if reason == "" && record.Judging != nil {
		reason = record.Judging.EndedEarly
	}
	return reason
}

// endingOf reads how the owned preview's mission ended. A game that has
// just left the preview passes through states that keep no account of it,
// and a completed mission is seen ended a moment before its debriefing is
// up; with settle, and in that moment, it asks again until the driver's
// deadline.
func endingOf(ctx context.Context, d drive.Driver, owned drive.Owned, settle bool) (drive.Ending, error) {
	var arrived *drive.Ending
	for {
		seen, err := d.EndingOf(ctx, owned)
		arriving := err == nil && seen.Ended && !seen.Failed && seen.Mode == protocol.Preview
		if arriving {
			arrived = &seen
		}
		// An ending already seen stays seen, whatever a later read says
		// while the game changes state.
		waiting := arriving || (err != nil && (settle || arrived != nil))
		if !waiting || d.Deadline.Sub(d.Now()) <= testEndingPoll || d.Sleep(ctx, testEndingPoll) != nil {
			if err != nil && arrived != nil {
				return *arrived, nil
			}
			return seen, err
		}
	}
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

// lintTest checks the setup and every condition for undefined local
// variables and returns each finding as a problem at its line of the test
// file, with the number of scripts checked.
func lintTest(ctx context.Context, runner check.Runner, test scenario.Test) ([]scenario.Problem, int, error) {
	type staged struct {
		what string
		line int
	}
	var scripts []string
	var where []staged
	if test.Setup != "" {
		scripts, where = append(scripts, test.Setup), append(where, staged{"setup", test.SetupLine})
	}
	for _, assertion := range test.Assertions {
		if assertion.Expect == scenario.EndsWithin {
			continue
		}
		scripts = append(scripts, assertion.Condition)
		where = append(where, staged{fmt.Sprintf("the condition of %q", assertion.Name), assertion.ConditionLine})
	}
	findings, err := check.LintScripts(ctx, runner, scripts)
	if err != nil {
		return nil, len(scripts), err
	}
	var problems []scenario.Problem
	for i, found := range findings {
		for _, finding := range found {
			problems = append(problems, scenario.Problem{Line: where[i].line + finding.Line,
				Message: fmt.Sprintf("%s: %s (%s, column %d). A local variable from another script of the test is not defined here.", where[i].what, finding.Message, finding.Code, finding.Column)})
		}
	}
	return problems, len(scripts), nil
}

func printProblems(stderr io.Writer, file string, problems []scenario.Problem) {
	for _, problem := range problems {
		fmt.Fprintf(stderr, "%s test: %s: %s\n", name, file, problem)
	}
}
