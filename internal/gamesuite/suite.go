// Package gamesuite runs the shared conformance cases against a running game
// and says, case by case, what the game did. It observes; it is not a gate.
package gamesuite

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/amterp/agentic-arma/internal/bridge/client"
	"github.com/amterp/agentic-arma/internal/bridge/conformance"
	"github.com/amterp/agentic-arma/internal/bridge/protocol"
)

// Results of one case.
const (
	Pass          = "pass"
	Fail          = "fail"
	NotApplicable = "not_applicable" // cannot run against the production build
	NotRun        = "not_run"        // could have run and did not
)

// Verdicts of a whole run.
const (
	VerdictPass        = "pass"
	VerdictFail        = "fail"
	VerdictIncomplete  = "incomplete"
	VerdictCouldNotRun = "could_not_run"
)

type CaseResult struct {
	Name   string `json:"name"`
	Kind   string `json:"kind"`
	Result string `json:"result"`
	Detail string `json:"detail,omitempty"`
}

// LapStep is one step of the edit, save, sync, preview, observe loop.
type LapStep struct {
	Lap       string `json:"lap"`
	Name      string `json:"name"`
	Result    string `json:"result"`
	ElapsedMS int64  `json:"elapsed_ms"`
	Detail    string `json:"detail,omitempty"`
}

// Lap is the loop run twice in one game. Its timings are recorded and
// never judged: a slow machine must not fail the suite.
type Lap struct {
	Result string `json:"result"`
	Detail string `json:"detail,omitempty"`
	// LaunchToBridgeMS is the cold cost the first lap pays and the second
	// does not: from asking for the game to its bridge answering.
	LaunchToBridgeMS int64     `json:"launch_to_bridge_ms,omitempty"`
	Steps            []LapStep `json:"steps"`
}

func NewLap(launchToBridgeMS int64, steps []LapStep) Lap {
	lap := Lap{Result: Pass, LaunchToBridgeMS: launchToBridgeMS, Steps: steps}
	for _, step := range steps {
		if step.Result == Fail {
			lap.Result, lap.Detail = Fail, fmt.Sprintf("%s lap, step %s: %s", step.Lap, step.Name, step.Detail)
			break
		}
		if step.Result == NotRun && lap.Result == Pass {
			lap.Result, lap.Detail = NotRun, step.Detail
		}
	}
	return lap
}

// LapNotApplicable is the lap of a run that did not start a game on a
// workspace of its own.
func LapNotApplicable(why string) Lap {
	return Lap{Result: NotApplicable, Detail: why, Steps: []LapStep{}}
}

type Report struct {
	Verdict         string         `json:"verdict"`
	Reason          string         `json:"reason,omitempty"`
	GameVersion     string         `json:"game_version,omitempty"`
	ProtocolVersion string         `json:"protocol_version"`
	StartedAt       string         `json:"started_at"`
	EndedAt         string         `json:"ended_at"`
	Counts          map[string]int `json:"counts"`
	Cases           []CaseResult   `json:"cases"`
	Lap             *Lap           `json:"lap,omitempty"`
}

// WithLap adds the lap to a finished report and judges the two together.
func (report Report) WithLap(lap Lap) Report {
	report.Lap = &lap
	return report.judge()
}

type Options struct {
	Bridge client.Client
	PID    uint32
	Sleep  func(context.Context, time.Duration) error
	Now    func() time.Time
	// OwnMissionDir is the mission folder this run made and opened. Cases
	// that change or save the mission run only when Eden has that folder
	// open; empty means the run opened someone else's mission.
	OwnMissionDir string
}

// CouldNotRun is the report for a run that never reached the bridge. Every
// case is listed as not run, so the file never reads as a shorter suite.
func CouldNotRun(reason string, now time.Time) Report {
	report := Report{Reason: reason, StartedAt: stamp(now)}
	cases, err := conformance.Cases()
	if err != nil {
		report.Reason += "; the conformance cases could not be read: " + err.Error()
	}
	for _, c := range cases {
		report.Cases = append(report.Cases, CaseResult{Name: c.Name, Kind: kind(c), Result: NotRun})
	}
	return report.finish(now)
}

func Run(ctx context.Context, options Options) Report {
	started := options.Now()
	subject := &gameSubject{Options: options}
	version, err := subject.exec(ctx, client.ProductVersionScript)
	if err != nil {
		return CouldNotRun("the bridge did not answer a first request: "+err.Error(), started)
	}
	report := Report{GameVersion: version, StartedAt: stamp(started)}
	cases, err := conformance.Cases()
	if err != nil {
		return CouldNotRun("the conformance cases could not be read: "+err.Error(), started)
	}
	for _, c := range cases {
		// Checked again before every such case: Eden could have opened
		// another mission since the last one.
		mutable, whyNot := false, ""
		if c.Wire != nil && c.Wire.OwnMission && c.Wire.FakeOnly == "" && options.OwnMissionDir != "" && ctx.Err() == nil {
			mutable, whyNot = subject.ownsMission(ctx)
		}
		result := CaseResult{Name: c.Name, Kind: kind(c)}
		switch {
		case ctx.Err() != nil:
			result.Result, result.Detail = NotRun, "the run was interrupted"
		case c.Wire != nil && c.Wire.FakeOnly != "":
			result.Result, result.Detail = NotApplicable, c.Wire.FakeOnly
		case c.Wire != nil && c.Wire.OwnMission && options.OwnMissionDir == "":
			result.Result, result.Detail = NotApplicable, "runs only on a mission the run made for itself, and this run did not open a copy of its own (it ran with --attach or --mission)"
		case c.Wire != nil && c.Wire.OwnMission && !mutable:
			result.Result, result.Detail = NotRun, "runs only on a mission the run made for itself, and the run could not confirm Eden has its own copy open: "+whyNot
		case c.Engine != nil:
			result.Result, result.Detail = NotApplicable, "exercises the engine's extension interface directly, which needs a probe extension; the production extension has no entry point for it"
		case c.Probe != nil:
			result.Result, result.Detail = NotApplicable, "a recorded observation with no executable form: "+c.Probe.Observed
		default:
			err := conformance.RunWire(ctx, subject, *c.Wire)
			switch {
			case err == nil:
				result.Result = Pass
			case errors.Is(err, conformance.ErrCannotEnter):
				result.Result, result.Detail = NotApplicable, err.Error()
			default:
				result.Result, result.Detail = Fail, err.Error()
			}
		}
		report.Cases = append(report.Cases, result)
	}
	// Leave the game where an agent would expect to find it.
	_ = subject.Enter(ctx, protocol.Eden)
	return report.finish(options.Now())
}

func (report Report) finish(ended time.Time) Report {
	report.ProtocolVersion = protocol.Version
	report.EndedAt = stamp(ended)
	report.Counts = map[string]int{Pass: 0, Fail: 0, NotApplicable: 0, NotRun: 0}
	for _, result := range report.Cases {
		report.Counts[result.Result]++
	}
	return report.judge()
}

func (report Report) judge() Report {
	lap := Lap{}
	if report.Lap != nil {
		lap = *report.Lap
	}
	switch {
	case report.Reason != "":
		report.Verdict = VerdictCouldNotRun
	case report.Counts[Fail] > 0 || lap.Result == Fail:
		report.Verdict = VerdictFail
	case report.Counts[NotRun] > 0 || report.Counts[Pass] == 0 || lap.Result == NotRun:
		report.Verdict = VerdictIncomplete
	default:
		report.Verdict = VerdictPass
	}
	return report
}

func kind(c conformance.Case) string {
	switch {
	case c.Engine != nil:
		return "engine"
	case c.Probe != nil:
		return "probe"
	}
	return "wire"
}

func stamp(t time.Time) string { return t.UTC().Format(time.RFC3339) }

func cannotEnter(mode protocol.Mode, why string) error {
	return fmt.Errorf("%w (%s): %s", conformance.ErrCannotEnter, mode, why)
}
