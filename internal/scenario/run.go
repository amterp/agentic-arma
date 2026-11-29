package scenario

import (
	"context"
	"errors"
	"fmt"
	"math"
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
		return r.leftPreview()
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
			r.giveUp(stop)
			return stop
		}
	}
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
		if assertion.decided {
			continue
		}
		if unplaced := assertion.unplaced; unplaced != nil {
			// Any later clock reading bounds when that evaluation ended.
			assertion.unplaced = nil
			r.sample(assertion, unplaced.reply, unplaced.before, before-r.start)
			if assertion.decided {
				continue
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
			assertion.unplaced = &unplaced{reply, before - r.start}
			return stop
		}
		r.sample(assertion, reply, before-r.start, after-r.start)
		before = after
	}
	return ""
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
		return r.leftPreview(), true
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
	if inside {
		a.cleanInWindow++
	}
	sampled := fmt.Sprintf("%d samples, the largest gap between them %s sim seconds, %d samples lost", a.Evaluations, seconds(*a.MaxGapSimSeconds), a.SamplesLost)
	switch {
	case held && inside && a.Expect == TrueWithin:
		r.decide(a, Pass, after, fmt.Sprintf("Seen true at %s sim seconds, within the limit of %s.", seconds(after), seconds(limit)))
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

// giveUp leaves every undecided assertion unjudged for one stated reason.
func (r *run) giveUp(reason string) {
	for _, assertion := range r.pending {
		if assertion.decided {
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
		r.decide(assertion, Unjudged, r.last-r.start, detail+".")
	}
}
