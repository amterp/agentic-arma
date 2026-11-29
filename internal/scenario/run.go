package scenario

import (
	"context"
	"errors"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/amterp/agentic-arma/internal/bridge/client"
	"github.com/amterp/agentic-arma/internal/bridge/drive"
	"github.com/amterp/agentic-arma/internal/bridge/protocol"
)

const (
	DefaultPollInterval = 250 * time.Millisecond
	requestLimit        = 10 * time.Second
	// silenceLimit is how long the bridge may go without answering before
	// the run stops waiting for it.
	silenceLimit = 30 * time.Second
	// accelerationTolerance covers the engine printing numbers with six digits.
	accelerationTolerance = 0.001
	// clockScript reads mission time to the millisecond. A bare `time`
	// comes back with six significant digits, which an hour into a mission
	// is a hundredth of a second and later a tenth.
	clockScript = "time toFixed 3"
	// clockMarginSeconds is how far from its limit a clock reading must be
	// to count as on one side of it, since the reading is rounded.
	clockMarginSeconds = 0.002
	// spanWorthNamingSeconds is how long an evaluation's bracketing clock
	// readings must be apart for a detail to give both: an ordinary
	// evaluation spans a few milliseconds, one placed by a later reading
	// can span seconds.
	spanWorthNamingSeconds = 0.1
)

// Judging is what Judge needs to reach the preview it judges.
type Judging struct {
	Bridge client.Client
	// Preview is the state every request is pinned to. Once the game is
	// in any other state, nothing more is sent.
	Preview client.Pin
	Sleep   func(context.Context, time.Duration) error
	Now     func() time.Time
	// LogEndByte returns the size of the game's log now, for the evidence
	// of an assertion decided now. It may be nil.
	LogEndByte   func() *int64
	PollInterval time.Duration
	// Ending reads how this run's mission ended, changing nothing. With
	// settle it may wait a bounded time for a game that is between states.
	// It is required: only a read that finds the mission running lets a
	// round's answers count.
	Ending func(ctx context.Context, settle bool) (drive.Ending, error)
}

// Judge runs the test's setup and evaluates its assertions in the preview
// the game is in, filling in the record. It returns the reason the run could
// not judge anything, or "" once judging began.
//
// A result is conservative. An assertion passes or fails only on evaluations
// that completed, raised no script error the game could see, and returned a
// boolean, and only when the mission clock read on both sides of an
// evaluation puts it on a known side of the limit.
func Judge(ctx context.Context, test Test, j Judging, record *Record) string {
	if j.PollInterval == 0 {
		j.PollInterval = DefaultPollInterval
	}
	run := &run{Judging: j, ctx: ctx, record: record, answeredAt: j.Now()}
	reason := run.judge(test)
	// Read before the caller ends the preview, so an ending the caller's
	// own cleanup causes is never taken for the mission's.
	run.recordEnding()
	return reason
}

func (run *run) judge(test Test) string {
	j, record := run.Judging, run.record

	if test.Setup != "" {
		reply, err := run.exec(test.Setup)
		record.Setup = &SetupRecord{}
		switch {
		case err != nil:
			record.Setup.Outcome = "unknown"
			return "the setup script did not complete, so the mission is in an unknown state: " + run.explain(err)
		case reply.Outcome != protocol.Completed || reply.ScriptError != protocol.NoErrorsObserved:
			record.Setup.Outcome, record.Setup.GameOutput = reply.Outcome, gameOutput(reply)
			return fmt.Sprintf("the setup script ended as %q with script errors %q, so the mission is in an unknown state. Its output is in setup.game_output", reply.Outcome, reply.ScriptError)
		}
		record.Setup.Outcome = reply.Outcome
	}

	acceleration := &AccelerationRecord{}
	wanted := 1.0
	if test.TimeAcceleration > 0 {
		wanted = test.TimeAcceleration
		acceleration.Requested = &test.TimeAcceleration
		reply, err := run.exec("setAccTime " + strconv.FormatFloat(wanted, 'f', -1, 64))
		if err != nil {
			return "time acceleration could not be set: " + run.explain(err)
		}
		if reply.Outcome != protocol.Completed || reply.ScriptError != protocol.NoErrorsObserved {
			return fmt.Sprintf("setting time acceleration ended as %q with script errors %q", reply.Outcome, reply.ScriptError)
		}
	}
	held, err := run.number("accTime")
	if err != nil {
		return "the game's time acceleration could not be read: " + run.explain(err)
	}
	acceleration.AtStart = rounded(held)
	if math.Abs(held-wanted) > accelerationTolerance {
		if test.TimeAcceleration > 0 {
			return fmt.Sprintf("the test asks for time acceleration %s and the game holds %s after being asked", seconds(wanted), seconds(held))
		}
		return fmt.Sprintf("the mission runs at time acceleration %s and the test file does not ask for any. Add `time_acceleration: %s` to the test file if that is intended", seconds(held), seconds(held))
	}

	start, err := run.clock()
	if err != nil {
		return "the mission clock could not be read: " + run.explain(err)
	}
	record.Judging = &JudgingRecord{MissionTimeAtStartSeconds: rounded(start), MissionTimeAtEndSeconds: rounded(start),
		TimeAcceleration: acceleration}
	run.start, run.last, run.began = start, start, j.Now()
	run.notEndedAt = start
	run.wallLimit = time.Duration(test.WallLimitSeconds * float64(time.Second))
	for i := range record.Assertions {
		run.pending = append(run.pending, &pending{AssertionRecord: &record.Assertions[i], condition: test.Assertions[i].Condition})
	}

	record.Judging.EndedEarly = run.rounds(wanted)

	record.Judging.MissionTimeAtEndSeconds = rounded(run.last)
	if ended, err := run.number("accTime"); err == nil {
		acceleration.AtEnd = roundedPointer(ended)
	}
	return ""
}

type run struct {
	Judging
	ctx        context.Context
	record     *Record
	pending    []*pending
	start      float64 // mission time when judging began
	last       float64 // the latest mission time read
	began      time.Time
	wallLimit  time.Duration
	answeredAt time.Time

	// ending is set once the game has said the mission ended.
	ending *observedEnding
	// endingUnknown says why the last read could not tell.
	endingUnknown string
	// notEndedAt is the mission time of the last read that found the
	// mission running.
	notEndedAt float64
	// runningReads counts the reads that found the mission running.
	runningReads int
	playerKilled bool
	// waited is set once a read has waited out a game between states, so
	// the wait is not paid twice.
	waited bool
	// heldSamples are answers counted only once a later read finds the
	// mission was still running after them. A read that fails keeps them.
	heldSamples []heldSample
}

type heldSample struct {
	assertion     *pending
	reply         protocol.ExecReply
	before, after float64
}

func (r *run) countHeldSamples() {
	for _, held := range r.heldSamples {
		if !held.assertion.decided {
			r.sample(held.assertion, held.reply, held.before, held.after)
		}
	}
	r.heldSamples = nil
}

// observedEnding is an ending the game reported. The mission ended no
// earlier than earliest and no later than latest, in mission time: a
// completed mission's ending is timed by the engine, and a failed one is
// seen at the first read after it.
type observedEnding struct {
	name             string
	failed           bool
	earliest, latest float64
	mode             protocol.Mode
}

func (e observedEnding) outcome() string {
	if e.failed {
		return Loss
	}
	return Win
}

// plainEnding is a name safe to repeat in a sentence this program writes.
func plainEnding(name string) string {
	if PlainEndingName(name) {
		return name
	}
	return "a name that is not a plain ending name (it is in ending.name)"
}

// look asks the game once how the mission ended, unless that is known,
// and says whether this read found the mission running.
func (r *run) look(settle bool) (running bool) {
	if r.ending != nil {
		return false
	}
	settle = settle && !r.waited
	r.waited = r.waited || settle
	seen, err := r.Ending(context.WithoutCancel(r.ctx), settle)
	var unknown *drive.EndingUnknown
	switch {
	case errors.As(err, &unknown):
		r.endingUnknown = unknown.Why
		return false
	case err != nil:
		r.endingUnknown = "the game did not answer when asked: " + err.Error()
		return false
	}
	at, err := strconv.ParseFloat(seen.MissionTimeS, 64)
	if err != nil || math.IsInf(at, 0) || math.IsNaN(at) {
		r.endingUnknown = "the game gave a mission time that is not a number"
		return false
	}
	r.endingUnknown = ""
	switch {
	case !seen.Ended:
		r.notEndedAt, r.playerKilled = max(r.notEndedAt, at), seen.PlayerKilled
		r.runningReads++
		return true
	case seen.Failed:
		earliest := min(r.notEndedAt, at)
		// A failed mission's clock stops at the failure, and the game
		// reports itself paused, unless the player had died. Only then
		// is the clock's reading the time it failed.
		if again, err := r.Ending(context.WithoutCancel(r.ctx), false); !r.playerKilled && seen.Paused && err == nil && again.Failed && again.Paused && again.MissionTimeS == seen.MissionTimeS {
			earliest = at
		}
		r.ending = &observedEnding{seen.Name, true, earliest, at, seen.Mode}
	default:
		r.ending = &observedEnding{seen.Name, false, at, at, seen.Mode}
	}
	return false
}

// left is called when a request found the game outside the preview.
func (r *run) left() string {
	r.look(true)
	if r.ending != nil {
		return r.endingReason()
	}
	return r.leftPreview()
}

func (r *run) endingReason() string {
	e := r.ending
	when := fmt.Sprintf("at %s sim seconds", seconds(e.latest-r.start))
	if e.earliest != e.latest {
		when = fmt.Sprintf("between %s and %s sim seconds", seconds(e.earliest-r.start), seconds(e.latest-r.start))
	}
	return fmt.Sprintf("the mission ended as %s (%s) %s", plainEnding(e.name), e.outcome(), when)
}

func (r *run) endingAssertion() *pending {
	for _, assertion := range r.pending {
		if assertion.Expect == EndsWithin {
			return assertion
		}
	}
	return nil
}

// judgeEnding decides an ending assertion against the ending the game
// reported. Times count from the start of judging. A known mismatch fails
// whatever else is uncertain.
func judgeEnding(want AssertedEnding, limit float64, e observedEnding, start float64) (result, detail string) {
	earliest, latest := e.earliest-start, e.latest-start
	reported := fmt.Sprintf("The mission ended as %s, a %s", plainEnding(e.name), e.outcome())
	switch {
	case !strings.EqualFold(want.Name, e.name):
		return Fail, fmt.Sprintf("%s, and the assertion names %s.", reported, want.Name)
	case want.Outcome != "" && want.Outcome != e.outcome():
		return Fail, fmt.Sprintf("%s, and the assertion expects a %s.", reported, want.Outcome)
	case earliest >= limit+clockMarginSeconds:
		return Fail, fmt.Sprintf("%s, no earlier than %s sim seconds, after the limit of %s.", reported, seconds(earliest), seconds(limit))
	case latest <= limit-clockMarginSeconds:
		return Pass, fmt.Sprintf("%s, at %s sim seconds, within the limit of %s.", reported, seconds(latest), seconds(limit))
	}
	return Unjudged, fmt.Sprintf("%s, between %s and %s sim seconds, and the limit is %s. Which side of the limit it ended on is not known.", reported, seconds(earliest), seconds(latest), seconds(limit))
}

// settleEnding decides what the mission's ending decides: the assertion
// about it, and the conditions that had to hold until it.
func (r *run) settleEnding() {
	e := r.ending
	at := e.latest - r.start
	// The mission answers scripts for a while after it ends, with its state
	// no longer the running mission's, so answers taken since the last read
	// that found it running are on neither side of the ending. One that had
	// to hold until the ending is set aside. Other kinds' stay held, never
	// counted, for the detail of the assertion left unjudged.
	kept := r.heldSamples[:0]
	for _, held := range r.heldSamples {
		switch assertion := held.assertion; {
		case assertion.decided:
		case assertion.Expect == FalseUntilEnding:
			isTrue, _ := drive.Condition(held.reply)
			assertion.SetAsideAnswers = append(assertion.SetAsideAnswers, isTrue)
		default:
			kept = append(kept, held)
		}
	}
	r.heldSamples = kept
	if asserted := r.endingAssertion(); asserted != nil && !asserted.decided {
		result, detail := judgeEnding(*asserted.Ending, asserted.LimitSimSeconds, *e, r.start)
		r.decide(asserted, result, at, detail)
	}
	r.closeUntilEnding(at)
}

// closeUntilEnding decides the conditions that had to hold until the
// ending, once the assertion about the ending is decided.
func (r *run) closeUntilEnding(at float64) {
	asserted := r.endingAssertion()
	if asserted == nil || !asserted.decided {
		return
	}
	for _, assertion := range r.pending {
		if assertion.Expect != FalseUntilEnding || assertion.decided {
			continue
		}
		// An answer whose closing clock read was lost, with no read since
		// that found the mission running, may be from after the ending.
		if unplaced := assertion.unplaced; unplaced != nil {
			assertion.unplaced = nil
			isTrue, _ := drive.Condition(unplaced.reply)
			assertion.SetAsideAnswers = append(assertion.SetAsideAnswers, isTrue)
		}
		setAside := setAsideNote(assertion.SetAsideAnswers)
		switch {
		case asserted.Result != Pass:
			r.decide(assertion, Unjudged, at, fmt.Sprintf("Not decided: the mission did not end as the assertion %q requires, so there is no ending to hold until. It was false at each of %d usable samples.%s", asserted.Name, assertion.Evaluations, setAside))
		case assertion.cleanInWindow == 0:
			r.decide(assertion, Unjudged, at, "No evaluation returned a result before the mission ended, so nothing is known about the time before the ending."+setAside)
		default:
			// The last evaluation may have run as early as the clock reading
			// before it, so the unobserved stretch is measured from there.
			last, from := *assertion.LastFalseAtSimSeconds, assertion.sampledFrom
			lastRan := fmt.Sprintf("the last at %s", seconds(last))
			if last-from > spanWorthNamingSeconds {
				lastRan = fmt.Sprintf("the last in an evaluation that ran between %s and %s", seconds(from), seconds(last))
			}
			observed := fmt.Sprintf("False at each of %d samples before the mission's ending at %s sim seconds, %s, so up to %s sim seconds before the ending were not observed; the largest gap between samples was %s sim seconds, %d samples lost.",
				assertion.Evaluations, seconds(at), lastRan, seconds(at-from), seconds(*assertion.MaxGapSimSeconds), assertion.SamplesLost)
			if slices.Contains(assertion.SetAsideAnswers, true) {
				// A true reading in the unobserved stretch is what a careful
				// author would look at first, so the detail opens with it.
				r.decide(assertion, Pass, at, "Passed on the samples before the ending, but an answer taken as the mission ended read TRUE and was set aside. The game answers scripts while a mission closes, so that answer cannot be placed before or after the ending; if the condition can turn true before the ending, it may have, unobserved. "+observed)
				continue
			}
			r.decide(assertion, Pass, at, observed+setAside)
		}
	}
}

// setAsideNote is the sentence a detail adds for answers taken as the
// mission ended.
func setAsideNote(answers []bool) string {
	switch {
	case len(answers) == 0:
		return ""
	case slices.Contains(answers, true):
		return " An answer taken as the mission ended read TRUE and was set aside: the game answers scripts while a mission closes, so that answer cannot be placed before or after the ending."
	}
	return " An answer taken as the mission ended read false and was set aside: the game answers scripts while a mission closes, so that answer cannot be placed before or after the ending."
}

// recordEnding puts what the game said about the mission's ending in the
// record, asking once more if no ending is known yet.
func (r *run) recordEnding() {
	r.look(true)
	record := &EndingRecord{MissionEnded: Unknown, Debriefing: Unknown}
	r.record.Ending = record
	switch e := r.ending; {
	case e != nil:
		record.MissionEnded, record.Outcome = Yes, e.outcome()
		name, truncated := cut(e.name)
		record.Name = &GameText{Source: gameOutputSource, Value: name, Truncated: truncated}
		record.MissionTimeSeconds = roundedPointer(e.latest)
		if r.record.Judging != nil {
			record.AtSimSeconds = roundedPointer(e.latest - r.start)
			if e.earliest != e.latest {
				record.NotBeforeSimSeconds = roundedPointer(e.earliest - r.start)
			}
		}
		switch {
		case e.failed:
			record.Debriefing = No
			record.Detail = "The mission ended as failed. The game then stays in the mission on its mission-failed screen and shows no debriefing."
		case e.mode == protocol.Debrief:
			record.Debriefing = Yes
		default:
			record.Detail = fmt.Sprintf("The game was in %q when it was asked, so whether a debriefing showed is not known.", e.mode)
		}
	case r.endingUnknown != "":
		record.Detail = "How the mission ended is not known: " + r.endingUnknown + "."
	default:
		record.MissionEnded, record.Debriefing = No, No
		record.Detail = "The mission was still running when judging stopped."
		if r.playerKilled {
			record.Detail = "The player had died and the mission was still running when judging stopped. The player's death does not end a mission."
		}
	}
}

type pending struct {
	*AssertionRecord
	condition string
	decided   bool
	// cleanInWindow counts usable samples known to lie inside the limit.
	cleanInWindow int
	sampledFrom   float64
	// unplaced is an answer whose evaluation has no clock reading after it yet.
	unplaced *unplaced
}

type unplaced struct {
	reply  protocol.ExecReply
	before float64
	// runningReads is the run's count when the answer came, so a later read
	// that found the mission running shows the answer preceded the ending.
	runningReads int
}

var errLeftPreview = errors.New("the game left the preview")

// exec sends one script to the preview. During judging it never outlasts
// the wall-clock limit.
func (r *run) exec(script string) (protocol.ExecReply, error) {
	limit := requestLimit
	if r.wallLimit > 0 {
		limit = min(limit, r.wallLimit-r.Now().Sub(r.began))
	}
	if limit < client.MinExecTimeout {
		return protocol.ExecReply{}, context.DeadlineExceeded
	}
	if err := r.ctx.Err(); err != nil {
		return protocol.ExecReply{}, err
	}
	pin := r.Preview
	reply, err := r.Bridge.Exec(r.ctx, client.Target{PID: pin.PID, Timeout: limit, Pin: &pin}, script)
	switch {
	case errors.Is(err, client.ErrStateChanged):
		r.answeredAt = r.Now()
		return reply, errLeftPreview
	case err != nil:
		return reply, err
	}
	r.answeredAt = r.Now()
	if reply.Outcome == protocol.Rejected {
		return reply, fmt.Errorf("the game rejected the request and ran nothing: %s", reply.Message)
	}
	return reply, nil
}

// number runs a script that must return a finite number.
func (r *run) number(script string) (float64, error) {
	reply, err := r.exec(script)
	if err != nil {
		return 0, err
	}
	if reply.Outcome != protocol.Completed || reply.ScriptError != protocol.NoErrorsObserved || reply.SQFType != "SCALAR" || reply.Value == nil {
		return 0, &unusable{fmt.Sprintf("`%s` ended as %q with a value of type %q", script, reply.Outcome, reply.SQFType)}
	}
	value, err := strconv.ParseFloat(*reply.Value, 64)
	if err != nil || math.IsInf(value, 0) || math.IsNaN(value) {
		return 0, &unusable{fmt.Sprintf("`%s` returned something that is not a finite number", script)}
	}
	return value, nil
}

// unusable is an answer the game gave that cannot be used as asked.
type unusable struct{ text string }

func (e *unusable) Error() string { return e.text }

func (r *run) explain(err error) string {
	var lost *client.Indeterminate
	switch {
	case errors.Is(err, errLeftPreview):
		return r.left()
	case errors.As(err, &lost):
		return "the request reached the game and its result is not known (" + lost.Error() + ")"
	}
	return err.Error()
}

func (r *run) leftPreview() string {
	status, err := r.Bridge.Status(r.ctx, client.Target{PID: r.Preview.PID, Timeout: requestLimit})
	if err != nil {
		return "the game left the preview this run started, and did not say where it is now"
	}
	return fmt.Sprintf("the game left the preview this run started and is now in %q", status.Mode)
}

// rounds polls until every assertion is decided, and returns the reason it
// stopped sooner if it did.
func (r *run) rounds(acceleration float64) string {
	for {
		stop := r.limitReached()
		if stop == "" {
			r.record.Judging.PollRounds++
			stop = r.round(acceleration)
		}
		if stop == "" && r.undecided() == 0 {
			return ""
		}
		if stop == "" && r.Sleep(r.ctx, r.PollInterval) != nil {
			stop = "the run was interrupted"
		}
		if stop != "" {
			return r.stopped(stop)
		}
	}
}

// stopped ends the judging for a reason. It asks about the ending first,
// since the mission may have ended since the last round, and returns the
// reason any assertion was left undecided, if one was.
func (r *run) stopped(stop string) string {
	running := r.look(false)
	if r.ending != nil {
		r.settleEnding()
		stop = r.endingReason()
	}
	if running {
		r.countHeldSamples()
	}
	r.placeBeforeEnding()
	if r.undecided() == 0 {
		return ""
	}
	r.giveUp(stop)
	return stop
}

// limitReached says why no further round may start, if one may not.
func (r *run) limitReached() string {
	switch {
	case r.ctx.Err() != nil:
		return "the run was interrupted"
	case r.Now().Sub(r.began) >= r.wallLimit:
		reason := fmt.Sprintf("the wall-clock limit of %s seconds passed with the mission clock at %s sim seconds", seconds(r.wallLimit.Seconds()), seconds(r.last-r.start))
		if status, err := r.Bridge.Status(r.ctx, client.Target{PID: r.Preview.PID, Timeout: requestLimit}); err == nil && status.Paused {
			reason += "; the game reports that it is paused, and mission time stands still while it is"
		}
		return reason
	case r.Now().Sub(r.answeredAt) >= silenceLimit:
		return fmt.Sprintf("the bridge has not answered for %s seconds", seconds(silenceLimit.Seconds()))
	}
	return ""
}

// round evaluates each undecided assertion once, with the mission clock read
// on both sides of it. It returns a reason when judging must stop.
func (r *run) round(acceleration float64) string {
	// A failed mission stays in the preview, so only asking shows it.
	running := r.look(false)
	if r.ending != nil {
		return r.endingReason()
	}
	if running {
		r.countHeldSamples()
	}
	r.placeBeforeEnding()
	if r.undecided() == 0 {
		return ""
	}
	if asserted := r.endingAssertion(); asserted != nil && !asserted.decided {
		if running := r.notEndedAt - r.start; running >= asserted.LimitSimSeconds+clockMarginSeconds {
			r.decide(asserted, Fail, running, fmt.Sprintf("The mission was still running at %s sim seconds, past the limit of %s.", seconds(running), seconds(asserted.LimitSimSeconds)))
			r.closeUntilEnding(running)
		}
	}
	held, err := r.number("accTime")
	if stop, lost := r.unanswered(err, nil); stop != "" || lost {
		return stop
	}
	if math.Abs(held-acceleration) > accelerationTolerance {
		return fmt.Sprintf("time acceleration changed from %s to %s during the run", seconds(acceleration), seconds(held))
	}
	before, err := r.clock()
	if stop, lost := r.unanswered(err, nil); stop != "" || lost {
		return stop
	}
	for _, assertion := range r.pending {
		if assertion.decided || assertion.Expect == EndsWithin {
			continue
		}
		if assertion.unplaced != nil && assertion.Expect == FalseUntilEnding {
			// A clock reading does not show the mission was running when the
			// answer came; only a read of the ending does (placeBeforeEnding).
			continue
		}
		if unplaced := assertion.unplaced; unplaced != nil {
			// Any later clock reading bounds when that evaluation ended, and
			// only a read that found the mission running since places it
			// before the ending.
			assertion.unplaced = nil
			if !running {
				r.heldSamples = append(r.heldSamples, heldSample{assertion, unplaced.reply, unplaced.before, before - r.start})
			} else {
				r.sample(assertion, unplaced.reply, unplaced.before, before-r.start)
				if assertion.decided {
					continue
				}
			}
		}
		reply, evalErr := r.exec(assertion.condition)
		if stop, lost := r.unanswered(evalErr, assertion); stop != "" || lost {
			// Without this evaluation the clock read before it brackets
			// nothing, so the round ends here.
			return stop
		}
		if _, kind := drive.Condition(reply); kind != drive.ConditionUsable {
			// No clock reading is needed to report a condition that
			// cannot be judged, and a failed one must not hide it.
			r.sample(assertion, reply, before-r.start, r.last-r.start)
			continue
		}
		after, err := r.clock()
		if stop, lost := r.unanswered(err, nil); stop != "" || lost {
			// The answer is known and when it was given is not. It is
			// kept until a clock reading can place it.
			assertion.unplaced = &unplaced{reply, before - r.start, r.runningReads}
			return stop
		}
		r.heldSamples = append(r.heldSamples, heldSample{assertion, reply, before - r.start, after - r.start})
		before = after
	}
	return ""
}

// placeBeforeEnding places an answer that had to stay false until the
// ending and is waiting for a clock read, once a read has found the mission
// running after it. That read's mission time bounds the answer, and for this
// kind only which side of the ending it lies on matters.
func (r *run) placeBeforeEnding() {
	for _, assertion := range r.pending {
		unplaced := assertion.unplaced
		if assertion.decided || assertion.Expect != FalseUntilEnding || unplaced == nil || r.runningReads == unplaced.runningReads {
			continue
		}
		assertion.unplaced = nil
		after := r.notEndedAt - r.start
		if held, _ := drive.Condition(unplaced.reply); held {
			assertion.Evaluations++
			r.decide(assertion, Fail, after, fmt.Sprintf("Seen true in an evaluation that ran between %s and %s sim seconds, before the mission ended. The clock read after it was lost, and a later read found the mission still running.", seconds(unplaced.before), seconds(after)))
			continue
		}
		r.sample(assertion, unplaced.reply, unplaced.before, after)
	}
}

func (r *run) clock() (float64, error) {
	reply, err := r.exec(clockScript)
	if err != nil {
		return 0, err
	}
	if reply.Outcome != protocol.Completed || reply.ScriptError != protocol.NoErrorsObserved || reply.SQFType != "STRING" || reply.Value == nil {
		return 0, &unusable{fmt.Sprintf("the mission clock read ended as %q with a value of type %q", reply.Outcome, reply.SQFType)}
	}
	now, err := strconv.ParseFloat(strings.Trim(*reply.Value, `"`), 64)
	if err != nil || math.IsInf(now, 0) || math.IsNaN(now) {
		return 0, &unusable{"the mission clock read returned something that is not a finite number"}
	}
	if now < r.last {
		return 0, &unusable{fmt.Sprintf("the mission clock went back from %s to %s seconds, so the mission restarted", seconds(r.last), seconds(now))}
	}
	r.last = now
	return now, nil
}

// unanswered sorts a failed request: one that ends the judging returns a
// reason, and one that only cost a sample reports it lost.
func (r *run) unanswered(err error, assertion *pending) (stop string, lost bool) {
	var bad *unusable
	switch {
	case err == nil:
		return "", false
	case errors.Is(err, errLeftPreview):
		return r.left(), true
	case errors.As(err, &bad):
		return bad.text, true
	}
	r.record.Judging.SamplesLost++
	if assertion != nil {
		assertion.SamplesLost++
	}
	return "", true
}

func (r *run) sample(a *pending, reply protocol.ExecReply, before, after float64) {
	limit := a.LimitSimSeconds
	held, kind := drive.Condition(reply)
	if kind != drive.ConditionUsable {
		problem := unusableCondition(reply, kind)
		a.GameOutput = gameOutput(reply)
		r.decide(a, Unjudged, after, fmt.Sprintf("At %s sim seconds %s. That is neither true nor false. The game's output is in game_output.", seconds(after), problem))
		return
	}
	a.Evaluations++
	// The previous evaluation may have run as early as the clock reading
	// before it, so the gap is measured from there.
	if gap := after - a.sampledFrom; a.MaxGapSimSeconds == nil || gap > *a.MaxGapSimSeconds {
		a.MaxGapSimSeconds = roundedPointer(gap)
	}
	a.sampledFrom = before
	inside := after <= limit-clockMarginSeconds
	past := before >= limit+clockMarginSeconds
	if a.Expect == FalseUntilEnding {
		// Its limit is the ending, which every sample precedes.
		inside, past = true, false
	}
	if inside {
		a.cleanInWindow++
	}
	sampled := fmt.Sprintf("%d samples, the largest gap between them %s sim seconds, %d samples lost", a.Evaluations, seconds(*a.MaxGapSimSeconds), a.SamplesLost)
	switch {
	case held && inside && a.Expect == TrueWithin:
		r.decide(a, Pass, after, fmt.Sprintf("Seen true at %s sim seconds, within the limit of %s.", seconds(after), seconds(limit)))
	case held && a.Expect == FalseUntilEnding:
		r.decide(a, Fail, after, fmt.Sprintf("Seen true at %s sim seconds, before the mission ended.", seconds(after)))
	case held && inside:
		r.decide(a, Fail, after, fmt.Sprintf("Seen true at %s sim seconds, inside the %s it had to stay false.", seconds(after), seconds(limit)))
	case held:
		lastFalse := "it was not seen false before that"
		if a.LastFalseAtSimSeconds != nil {
			lastFalse = fmt.Sprintf("it was last seen false at %s", seconds(*a.LastFalseAtSimSeconds))
		}
		r.decide(a, Unjudged, after, fmt.Sprintf("First seen true in an evaluation that ran between %s and %s sim seconds, and the limit is %s; %s. Which side of the limit it turned true on is not known.", seconds(before), seconds(after), seconds(limit), lastFalse))
	case past && a.cleanInWindow == 0:
		r.decide(a, Unjudged, after, fmt.Sprintf("False at %s sim seconds, after the limit of %s, and no evaluation inside the limit returned a result, so nothing is known about the time it covers.", seconds(after), seconds(limit)))
	case past && a.Expect == TrueWithin:
		r.decide(a, Fail, after, fmt.Sprintf("Not seen true within the limit of %s sim seconds: false at each of %s, the last at %s.", seconds(limit), sampled, seconds(after)))
	case past:
		r.decide(a, Pass, after, fmt.Sprintf("False at each of %s, through %s sim seconds (the limit is %s).", sampled, seconds(after), seconds(limit)))
	}
	if !held {
		a.LastFalseAtSimSeconds = roundedPointer(after)
	}
}

// unusableCondition says why a reply is neither true nor false.
func unusableCondition(reply protocol.ExecReply, kind drive.ConditionKind) string {
	switch {
	case reply.Outcome == protocol.Aborted:
		return fmt.Sprintf("a script error ended the condition before it returned (%d script errors reported)", len(reply.Errors))
	case reply.Outcome == protocol.ResultTooLarge:
		return "the condition returned a value too large to send, so not a boolean"
	case reply.Outcome != protocol.Completed:
		return fmt.Sprintf("the condition ended as %q", reply.Outcome)
	case reply.ScriptError == protocol.ErrorsObserved:
		return fmt.Sprintf("the condition raised %d script errors", max(len(reply.Errors), 1))
	case kind == drive.ConditionScriptFailed:
		return "the game could not say whether the condition raised script errors"
	case kind == drive.ConditionNil:
		return "the condition returned nothing (nil). An undefined variable reads as nil without raising an error"
	}
	return fmt.Sprintf("the condition returned a value of type %s, not a boolean", reply.SQFType)
}

func (r *run) decide(a *pending, result string, at float64, detail string) {
	a.decided = true
	a.Result, a.Detail = result, detail
	a.DecidedAtSimSeconds = roundedPointer(at)
	a.DecidedAtWallSeconds = roundedPointer(r.Now().Sub(r.began).Seconds())
	if r.LogEndByte != nil {
		a.LogEndByte = r.LogEndByte()
	}
}

func (r *run) undecided() int {
	count := 0
	for _, assertion := range r.pending {
		if !assertion.decided {
			count++
		}
	}
	return count
}

// uncounted is the sentence a detail adds for an assertion's answers that
// no read found the mission running after, which judging never counted.
func (r *run) uncounted(a *pending) string {
	answers, anyTrue := 0, false
	for _, held := range r.heldSamples {
		if held.assertion == a {
			answers++
			isTrue, _ := drive.Condition(held.reply)
			anyTrue = anyTrue || isTrue
		}
	}
	if answers == 0 {
		return ""
	}
	why := "no later read of how the mission stood found it still running"
	switch {
	case r.ending != nil:
		why = "the mission ended before a read found it still running after them"
	case r.endingUnknown != "":
		why = "how the mission stood could not be read after them: " + r.endingUnknown
	}
	counted := fmt.Sprintf("%d answers taken after the last read that found the mission running were", answers)
	read := "all read false"
	if anyTrue {
		read = "at least one read TRUE"
	}
	if answers == 1 {
		counted = "1 answer taken after the last read that found the mission running was"
		read = "it read false"
		if anyTrue {
			read = "it read TRUE"
		}
	}
	return fmt.Sprintf(" %s not counted, because %s; %s.", counted, why, read)
}

// giveUp leaves every undecided assertion unjudged for one stated reason.
func (r *run) giveUp(reason string) {
	for _, assertion := range r.pending {
		if assertion.decided {
			continue
		}
		if assertion.Expect == EndsWithin {
			r.decide(assertion, Unjudged, r.last-r.start, fmt.Sprintf("Not decided: %s. The mission was last known to be running at %s sim seconds.", reason, seconds(r.notEndedAt-r.start)))
			continue
		}
		detail := fmt.Sprintf("Not decided: %s. It had %d usable samples", reason, assertion.Evaluations)
		if assertion.LastFalseAtSimSeconds != nil {
			detail += fmt.Sprintf(", the last false at %s sim seconds", seconds(*assertion.LastFalseAtSimSeconds))
		}
		if assertion.unplaced != nil {
			if held, _ := drive.Condition(assertion.unplaced.reply); held {
				detail += ". Its last evaluation returned true, and the clock could not be read after it"
			}
		}
		r.decide(assertion, Unjudged, r.last-r.start, detail+"."+r.uncounted(assertion))
	}
}
