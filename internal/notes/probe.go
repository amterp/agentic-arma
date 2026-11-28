package notes

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/amterp/agentic-arma/internal/bridge/client"
	"github.com/amterp/agentic-arma/internal/bridge/protocol"
)

type Result string

const (
	Pass          Result = "pass"
	Mismatch      Result = "mismatch"
	Skipped       Result = "skipped"
	Unavailable   Result = "unavailable"
	Indeterminate Result = "indeterminate"
)

type ProbeResult struct {
	ID                 string        `json:"id"`
	CheckedGameVersion string        `json:"checked_game_version"`
	TargetGameVersion  string        `json:"target_game_version,omitempty"`
	PID                uint32        `json:"pid,omitempty"`
	Mode               protocol.Mode `json:"mode,omitempty"`
	Result             Result        `json:"result"`
	Reason             string        `json:"reason,omitempty"`
	RequestID          string        `json:"request_id,omitempty"`
	Expected           *Expected     `json:"expected,omitempty"`
	Actual             *Expected     `json:"actual,omitempty"`
}

func Recheck(ctx context.Context, all []Note, bridge client.Client, target client.Target,
	publish func(ProbeResult) error) error {
	status, err := bridge.Status(ctx, target)
	target.PID, target.ExpectedGeneration, target.ExpectedMode = status.PID, status.Generation, status.Mode
	var version string
	var versionErr error
	if err == nil && slices.ContainsFunc(all, func(note Note) bool {
		return note.Probe != nil && slices.Contains(note.Probe.Modes, status.Mode)
	}) {
		version, versionErr = productVersion(ctx, bridge, target)
	}
	for _, note := range all {
		result := ProbeResult{ID: note.ID, CheckedGameVersion: note.GameVersion, PID: status.PID, Mode: status.Mode}
		switch {
		case note.Probe == nil:
			result.Result, result.Reason = Skipped, "source only"
		case err != nil:
			result.failed(err)
		case !slices.Contains(note.Probe.Modes, status.Mode):
			result.Result, result.Reason = Skipped, "probe does not cover this game mode"
		case versionErr != nil:
			result.failed(versionErr)
		default:
			result.compare(ctx, bridge, target, note.Probe)
		}
		result.TargetGameVersion = version
		if err := publish(result); err != nil {
			return err
		}
	}
	return nil
}

func productVersion(ctx context.Context, bridge client.Client, target client.Target) (string, error) {
	reply, err := bridge.Exec(ctx, target, client.ProductVersionScript)
	if err != nil {
		return "", err
	}
	if reply.Outcome != protocol.Completed || reply.ScriptError != protocol.NoErrorsObserved ||
		reply.SQFType != "STRING" || reply.Value == nil {
		return "", errors.New("could not read a complete product version from the game")
	}
	version, err := strconv.Unquote(*reply.Value)
	if err != nil || strings.TrimSpace(version) == "" {
		return "", errors.New("the game returned an invalid product version")
	}
	return version, nil
}

func (r *ProbeResult) failed(err error) {
	r.Result, r.Reason = Unavailable, err.Error()
	var unknown *client.Indeterminate
	if errors.As(err, &unknown) {
		r.Result, r.RequestID = Indeterminate, unknown.ID
	}
}

func (r *ProbeResult) compare(ctx context.Context, bridge client.Client, target client.Target, probe *Probe) {
	reply, err := bridge.Exec(ctx, target, probe.Script)
	if err != nil {
		r.failed(err)
		return
	}
	r.RequestID = reply.ID
	actual := Expected{reply.Outcome, reply.ScriptError, reply.SQFType, reply.Value}
	switch {
	case reply.Outcome != protocol.Completed || reply.ScriptError == protocol.ErrorsUnavailable || reply.ErrorsTruncated:
		r.Result, r.Reason = Unavailable, fmt.Sprintf("probe ended as %q with error state %q", reply.Outcome, reply.ScriptError)
		r.Expected, r.Actual = &probe.Expect, &actual
	case actual.Outcome != probe.Expect.Outcome || actual.ScriptErrors != probe.Expect.ScriptErrors ||
		actual.SQFType != probe.Expect.SQFType || actual.Value == nil || *actual.Value != *probe.Expect.Value:
		r.Result = Mismatch
		r.Expected, r.Actual = &probe.Expect, &actual
	default:
		r.Result = Pass
	}
}
