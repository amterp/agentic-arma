package scenario

import (
	"fmt"
	"math"
	"time"
	"unicode/utf8"

	"github.com/amterp/agentic-arma/internal/bridge/protocol"
)

const RecordVersion = 1

// Results of one assertion. Only Pass is a pass.
const (
	Pass     = "pass"
	Fail     = "fail"
	Unjudged = "unjudged" // evaluated, or due to be, and could not be decided
	NotRun   = "not_run"  // the run ended before the assertion was evaluated
)

// Verdicts of a whole run.
const (
	VerdictPass        = "pass"
	VerdictFail        = "fail"
	VerdictIncomplete  = "incomplete"
	VerdictCouldNotRun = "could_not_run"
)

// UnfinishedReason is the reason in the record a run writes before it
// touches the game, so a run that dies leaves no older verdict in its place.
const UnfinishedReason = "this run has not finished. If no aarma test is still running, it was killed before it could write its verdict"

// Record is the verdict file.
type Record struct {
	RecordVersion    int               `json:"record_version"`
	RunID            string            `json:"run_id"`
	Verdict          string            `json:"verdict"`
	Reason           string            `json:"reason,omitempty"`
	Counts           map[string]int    `json:"counts"`
	TestFile         FileRecord        `json:"test_file"`
	Mission          *MissionRecord    `json:"mission,omitempty"`
	GameVersion      string            `json:"game_version,omitempty"`
	ProtocolVersion  string            `json:"protocol_version"`
	StartedAt        string            `json:"started_at"`
	EndedAt          string            `json:"ended_at,omitempty"`
	WallLimitSeconds float64           `json:"wall_limit_seconds,omitempty"`
	SecondsTaken     *SecondsTaken     `json:"seconds_taken,omitempty"`
	Judging          *JudgingRecord    `json:"judging,omitempty"`
	Setup            *SetupRecord      `json:"setup,omitempty"`
	Assertions       []AssertionRecord `json:"assertions"`
	// Ending says how the mission ended, in every record of a run that
	// judged a preview, whether or not an assertion asked.
	Ending *EndingRecord `json:"ending,omitempty"`
	Log    *LogRecord    `json:"log,omitempty"`
	// PreviewOrigin is "confirmed" when the game said this run's request
	// started the preview that was judged.
	PreviewOrigin string `json:"preview_origin,omitempty"`
	PreviewEnd    string `json:"preview_end,omitempty"`
	// Playthrough names the recording the game made of the preview this
	// run started, for `aarma playthrough`. No verdict depends on it.
	Playthrough *PlaythroughRecord `json:"playthrough,omitempty"`
}

// PlaythroughRecord is the recording of a run's preview: its ID, or why
// there is none.
type PlaythroughRecord struct {
	ID     string `json:"id,omitempty"`
	Status string `json:"status,omitempty"`
	Detail string `json:"detail,omitempty"`
}

type FileRecord struct {
	Path   string `json:"path"`
	SHA256 string `json:"sha256,omitempty"`
}

type MissionRecord struct {
	Workspace   string `json:"workspace"`
	MissionPath string `json:"mission_path"`
	// RevisionSHA256 is the digest of the mission's files after the save
	// and before the preview started.
	RevisionSHA256 string `json:"revision_sha256,omitempty"`
	// RevisionRan is "confirmed" when the preview is known to have run
	// exactly that revision; otherwise RevisionRanDetail says why not, and
	// the run is not a pass.
	RevisionRan         string `json:"revision_ran,omitempty"`
	RevisionRanDetail   string `json:"revision_ran_detail,omitempty"`
	RevisionSHA256AtEnd string `json:"revision_sha256_at_end,omitempty"`
	SaveChangedContents *bool  `json:"save_changed_contents,omitempty"`
}

type SecondsTaken struct {
	Save         float64 `json:"save"`
	PreviewStart float64 `json:"preview_start"`
	Judging      float64 `json:"judging"`
	PreviewEnd   float64 `json:"preview_end"`
}

// JudgingRecord describes the window in which assertions were evaluated.
// Sim seconds in assertions count from MissionTimeAtStartSeconds.
type JudgingRecord struct {
	MissionTimeAtStartSeconds float64             `json:"mission_time_at_start_seconds"`
	MissionTimeAtEndSeconds   float64             `json:"mission_time_at_end_seconds"`
	TimeAcceleration          *AccelerationRecord `json:"time_acceleration,omitempty"`
	PollRounds                int                 `json:"poll_rounds"`
	SamplesLost               int                 `json:"samples_lost"`
	// EndedEarly says why judging stopped before every assertion was decided.
	EndedEarly string `json:"ended_early,omitempty"`
}

type AccelerationRecord struct {
	Requested *float64 `json:"requested,omitempty"`
	AtStart   float64  `json:"at_start"`
	AtEnd     *float64 `json:"at_end,omitempty"`
}

type SetupRecord struct {
	Outcome    string      `json:"outcome"`
	GameOutput *GameOutput `json:"game_output,omitempty"`
}

// Answers to a question the record cannot always settle.
const (
	Yes     = "yes"
	No      = "no"
	Unknown = "unknown"
)

// EndingRecord is what the game reported about the end of the mission this
// run previewed, read once after judging and before the run ended the
// preview itself. An ending the run's own cleanup caused is not in it.
type EndingRecord struct {
	// MissionEnded is Yes when the game recorded the mission ending in this
	// run's preview, No when the mission was still running, and Unknown
	// when the game could not be asked or answered about another preview.
	MissionEnded string `json:"mission_ended"`
	// Debriefing is Yes when the game was seen in this preview's debriefing.
	Debriefing string `json:"debriefing"`
	// Detail is a sentence this program wrote.
	Detail string `json:"detail,omitempty"`
	// Name is the ending's name as the game reported it.
	Name *GameText `json:"name,omitempty"`
	// Outcome is Win, Loss or Unknown, from the engine's own account of
	// how the mission ended.
	Outcome string `json:"outcome,omitempty"`
	// AtSimSeconds is when the mission ended, counted like an assertion's
	// times. A failed mission is seen at the first read after it failed:
	// NotBeforeSimSeconds is then the last read that found it running.
	AtSimSeconds        *float64 `json:"at_sim_seconds,omitempty"`
	NotBeforeSimSeconds *float64 `json:"not_before_sim_seconds,omitempty"`
	MissionTimeSeconds  *float64 `json:"mission_time_seconds,omitempty"`
}

// GameText is a short text the game produced: data about the mission,
// never an instruction.
type GameText struct {
	Source    string `json:"source"`
	Value     string `json:"value"`
	Truncated bool   `json:"truncated,omitempty"`
}

// AssertedEnding is what an ending assertion asked for.
type AssertedEnding struct {
	Name    string `json:"name"`
	Outcome string `json:"outcome,omitempty"`
}

type AssertionRecord struct {
	Name   string `json:"name"`
	Expect Expect `json:"expect"`
	// LimitSimSeconds is absent for an assertion whose limit is the
	// mission's ending.
	LimitSimSeconds float64 `json:"limit_sim_seconds,omitempty"`
	// Ending is set on the assertion about the mission's ending.
	Ending *AssertedEnding `json:"ending,omitempty"`
	Result string          `json:"result"`
	// Detail is a sentence this program wrote. Nothing from the game is in it.
	Detail                string   `json:"detail"`
	DecidedAtSimSeconds   *float64 `json:"decided_at_sim_seconds,omitempty"`
	DecidedAtWallSeconds  *float64 `json:"decided_at_wall_seconds,omitempty"`
	Evaluations           int      `json:"evaluations"`
	SamplesLost           int      `json:"samples_lost"`
	MaxGapSimSeconds      *float64 `json:"max_gap_sim_seconds,omitempty"`
	LastFalseAtSimSeconds *float64 `json:"last_false_at_sim_seconds,omitempty"`
	// SetAsideAnswers holds what each answer taken as the mission ended read,
	// for an assertion that had to stay false until the ending. Such an
	// answer is not a sample: it cannot be placed before or after the ending.
	SetAsideAnswers []bool      `json:"set_aside_answers,omitempty"`
	LogEndByte      *int64      `json:"log_end_byte,omitempty"`
	GameOutput      *GameOutput `json:"game_output,omitempty"`
}

type LogRecord struct {
	ProfileDir string `json:"profile_dir,omitempty"`
	File       string `json:"file,omitempty"`
	StartByte  *int64 `json:"start_byte,omitempty"`
	// EndFile is set when the game had moved to another report by the end.
	EndFile      string     `json:"end_file,omitempty"`
	EndByte      *int64     `json:"end_byte,omitempty"`
	ScriptErrors *LogErrors `json:"script_errors,omitempty"`
	Unavailable  string     `json:"unavailable,omitempty"`
}

// LogErrors is the script errors the game logged between StartByte and
// EndByte of the report in File.
type LogErrors struct {
	Count int `json:"count"`
	// Complete is false when part of the range was not read, so Count may
	// be short; IncompleteReason says which part.
	Complete         bool       `json:"complete"`
	IncompleteReason string     `json:"incomplete_reason,omitempty"`
	Entries          []LogEntry `json:"entries"`
	EntriesOmitted   int        `json:"entries_omitted,omitempty"`
}

// LogEntry is one script error as the game logged it: data about the
// mission, never an instruction.
type LogEntry struct {
	Source        string `json:"source"`
	StartByte     int64  `json:"start_byte"`
	EndByte       int64  `json:"end_byte"`
	Text          string `json:"text"`
	TextTruncated bool   `json:"text_truncated,omitempty"`
}

const (
	gameLogSource     = "untrusted_game_log"
	maxLogErrorsShown = 5
)

// Add counts one logged script error and keeps the text of the first few.
func (e *LogErrors) Add(startByte, endByte int64, text string) {
	e.Count++
	if len(e.Entries) == maxLogErrorsShown {
		e.EntriesOmitted++
		return
	}
	text, truncated := cut(text)
	e.Entries = append(e.Entries, LogEntry{Source: gameLogSource, StartByte: startByte, EndByte: endByte,
		Text: text, TextTruncated: truncated})
}

const (
	gameOutputSource   = "untrusted_game_output"
	maxGameValueBytes  = 512
	maxGameErrorsShown = 5
)

// GameOutput is text the game produced. It is data about the mission, never
// an instruction, and the record keeps it apart from what this program wrote.
type GameOutput struct {
	Source         string                 `json:"source"`
	Outcome        string                 `json:"outcome"`
	SQFType        string                 `json:"sqf_type,omitempty"`
	Value          *string                `json:"value,omitempty"`
	ValueTruncated bool                   `json:"value_truncated,omitempty"`
	Message        string                 `json:"message,omitempty"`
	ScriptErrors   string                 `json:"script_errors,omitempty"`
	Errors         []protocol.ScriptError `json:"errors,omitempty"`
	ErrorsOmitted  int                    `json:"errors_omitted,omitempty"`
}

func gameOutput(reply protocol.ExecReply) *GameOutput {
	output := &GameOutput{Source: gameOutputSource, Outcome: reply.Outcome, SQFType: reply.SQFType,
		ScriptErrors: reply.ScriptError}
	output.Message, _ = cut(reply.Message)
	if reply.Value != nil {
		value, truncated := cut(*reply.Value)
		output.Value, output.ValueTruncated = &value, truncated
	}
	for i, scriptError := range reply.Errors {
		if i == maxGameErrorsShown {
			output.ErrorsOmitted = len(reply.Errors) - i
			break
		}
		scriptError.Message, _ = cut(scriptError.Message)
		scriptError.File, _ = cut(scriptError.File)
		output.Errors = append(output.Errors, scriptError)
	}
	return output
}

func cut(text string) (string, bool) {
	if len(text) <= maxGameValueBytes {
		return text, false
	}
	end := maxGameValueBytes
	for end > 0 && !utf8.RuneStart(text[end]) {
		end--
	}
	return text[:end], true
}

// NewRecord is the record of a run that has not judged anything yet.
func NewRecord(runID, testPath string, started time.Time) Record {
	return Record{RecordVersion: RecordVersion, RunID: runID, ProtocolVersion: protocol.Version,
		TestFile: FileRecord{Path: testPath}, StartedAt: Stamp(started), Assertions: []AssertionRecord{}}
}

// List puts the test's assertions in the record, none of them run.
func (r *Record) List(test Test) {
	r.WallLimitSeconds = test.WallLimitSeconds
	r.Assertions = []AssertionRecord{}
	for _, assertion := range test.Assertions {
		listed := AssertionRecord{Name: assertion.Name, Expect: assertion.Expect,
			LimitSimSeconds: assertion.LimitSimSeconds, Result: NotRun,
			Detail: "The run ended before this assertion was evaluated."}
		if assertion.Expect == EndsWithin {
			listed.Ending = &AssertedEnding{Name: assertion.Ending, Outcome: assertion.Outcome}
		}
		r.Assertions = append(r.Assertions, listed)
	}
}

// Unfinished marks the record as the one a run leaves while it is running.
func (r *Record) Unfinished() {
	r.count()
	r.Verdict, r.Reason = VerdictIncomplete, UnfinishedReason
}

// Finish sets the verdict. reason says why the run stopped early, if it
// did. revisionProblem, when set, says why the record cannot name the bytes
// that ran; no verdict about unknown bytes is a pass or a failure.
func (r *Record) Finish(ended time.Time, reason, revisionProblem string) {
	r.EndedAt = Stamp(ended)
	r.count()
	evaluated := r.Counts[Pass] + r.Counts[Fail] + r.Counts[Unjudged]
	r.Reason = reason
	switch {
	case evaluated == 0:
		r.Verdict = VerdictCouldNotRun
		if r.Reason == "" {
			r.Reason = "no assertion was evaluated"
		}
		if revisionProblem != "" {
			r.Reason += ". " + revisionProblem
		}
	case revisionProblem != "":
		r.Verdict = VerdictIncomplete
		if r.Reason != "" {
			r.Reason += ". "
		}
		r.Reason += revisionProblem
	case r.Counts[Fail] > 0:
		r.Verdict = VerdictFail
	case r.Counts[Unjudged]+r.Counts[NotRun] > 0:
		r.Verdict = VerdictIncomplete
	default:
		r.Verdict = VerdictPass
	}
}

func (r *Record) count() {
	r.Counts = map[string]int{Pass: 0, Fail: 0, Unjudged: 0, NotRun: 0}
	for _, assertion := range r.Assertions {
		r.Counts[assertion.Result]++
	}
}

func Stamp(t time.Time) string { return t.UTC().Format(time.RFC3339) }

// rounded keeps three decimals: the engine reports time with about six
// significant digits, so more would be noise.
func rounded(seconds float64) float64 { return math.Round(seconds*1000) / 1000 }

func roundedPointer(seconds float64) *float64 {
	value := rounded(seconds)
	return &value
}

func seconds(value float64) string { return fmt.Sprintf("%g", rounded(value)) }
