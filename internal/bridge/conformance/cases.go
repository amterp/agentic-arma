// Package conformance contains the bridge cases shared by the fake and game tests.
package conformance

import (
	_ "embed"
	"encoding/json"
	"fmt"

	"github.com/amterp/agentic-arma/internal/bridge/protocol"
)

//go:embed cases.json
var dataset []byte

type Case struct {
	Name   string      `json:"name"`
	Engine *EngineCase `json:"engine,omitempty"`
	Wire   *WireCase   `json:"wire,omitempty"`
	Probe  *Probe      `json:"probe,omitempty"`
}

type EngineCase struct {
	Action      string `json:"action"`
	Count       int    `json:"count,omitempty"`
	OutputBytes int    `json:"output_bytes,omitempty"`
	FirstReturn int    `json:"first_return,omitempty"`
	LastReturn  int    `json:"last_return,omitempty"`
	Overflow    int    `json:"overflow,omitempty"`
	Delivered   int    `json:"delivered,omitempty"`
}

type WireCase struct {
	// Operation is the typed operation the case sends; empty means exec.
	Operation string `json:"operation,omitempty"`
	// Fields are the operation's own request fields.
	Fields map[string]any `json:"fields,omitempty"`
	// WantFields are reply fields that must equal these values.
	WantFields map[string]any `json:"want_fields,omitempty"`
	// WantGreater names two numeric reply fields; the first must exceed the second.
	WantGreater []string    `json:"want_greater,omitempty"`
	WantDelta   *FieldDelta `json:"want_delta,omitempty"`
	// ID is the request ID of the step's hello and request, for a case that
	// must tell its requests apart. Empty means the shared default.
	ID string `json:"id,omitempty"`
	// Await, on a follow-up step, waits for the game to reach a mode by
	// reading its status only. The step never drives the game there, so it
	// cannot start or end a preview of its own.
	Await protocol.Mode `json:"await,omitempty"`
	// WaitMs lets this much time pass before Await, for a mode the game
	// reaches by itself some time after an earlier step.
	WaitMs int `json:"wait_ms,omitempty"`
	// FieldsRemembered sets request fields to values an earlier step
	// remembered: field name to remembered name.
	FieldsRemembered map[string]string `json:"fields_remembered,omitempty"`
	// FieldsRememberedLists sets request fields to lists of remembered
	// values: field name to remembered names.
	FieldsRememberedLists map[string][]string `json:"fields_remembered_lists,omitempty"`
	// Remember keeps numeric reply fields, by a name of the case's choosing,
	// for a later step's WantDelta or FieldsRemembered.
	Remember map[string]string `json:"remember,omitempty"`
	// WantDiffer names two reply fields that must not be equal.
	WantDiffer []string `json:"want_differ,omitempty"`
	// OwnMission marks a case that may run only on a mission the run made
	// for itself: it changes or saves the open mission, sends a request
	// that would if the addon wrongly admitted it, or expects the fixture's
	// own contents.
	OwnMission bool       `json:"own_mission,omitempty"`
	Then       []WireCase `json:"then,omitempty"`
	// FakeOnly says why the case cannot be set up in the real game.
	FakeOnly         string         `json:"fake_only,omitempty"`
	Mode             protocol.Mode  `json:"mode,omitempty"`
	Body             string         `json:"body,omitempty"`
	Script           string         `json:"script,omitempty"`
	LiteralCopies    int            `json:"literal_copies,omitempty"`
	Override         map[string]any `json:"override,omitempty"`
	SecondConnection bool           `json:"second_connection,omitempty"`
	AdvanceMs        int            `json:"advance_ms,omitempty"`
	Enter            protocol.Mode  `json:"enter,omitempty"`
	WantOutcome      string         `json:"want_outcome,omitempty"`
	WantErrors       int            `json:"want_errors,omitempty"`
	WantMessage      string         `json:"want_message,omitempty"`
	WantValue        *string        `json:"want_value,omitempty"`
	// WantPositionBytes is the first script error's offset into the script, in UTF-8 bytes.
	WantPositionBytes string `json:"want_position_bytes,omitempty"`
	// WantErrorMessage is the message of every script error in the reply.
	WantErrorMessage string `json:"want_error_message,omitempty"`
}

// FieldDelta says a numeric reply field differs by exactly By from another
// field of the same reply, or from a value an earlier step remembered.
type FieldDelta struct {
	Before           string `json:"before,omitempty"`
	BeforeRemembered string `json:"before_remembered,omitempty"`
	After            string `json:"after"`
	By               int    `json:"by"`
}

type Probe struct {
	GameVersion string `json:"game_version"`
	Input       string `json:"input"`
	Observed    string `json:"observed"`
}

func Cases() ([]Case, error) {
	var cases []Case
	if err := json.Unmarshal(dataset, &cases); err != nil {
		return nil, err
	}
	names := make(map[string]bool, len(cases))
	for _, c := range cases {
		kinds := 0
		for _, present := range []bool{c.Engine != nil, c.Wire != nil, c.Probe != nil} {
			if present {
				kinds++
			}
		}
		if c.Name == "" || names[c.Name] || kinds != 1 {
			return nil, fmt.Errorf("invalid conformance case %q", c.Name)
		}
		if c.Wire != nil {
			if err := validateWire(*c.Wire); err != nil {
				return nil, fmt.Errorf("conformance case %q: %w", c.Name, err)
			}
			if err := validateRemembered(*c.Wire); err != nil {
				return nil, fmt.Errorf("conformance case %q: %w", c.Name, err)
			}
			for _, step := range c.Wire.Then {
				if !c.Wire.OwnMission || !step.OwnMission || len(step.Then) != 0 ||
					step.Mode != "" || step.Enter != "" || step.FakeOnly != "" {
					return nil, fmt.Errorf("conformance case %q has an invalid follow-up step", c.Name)
				}
				if err := validateWire(step); err != nil {
					return nil, fmt.Errorf("conformance case %q follow-up: %w", c.Name, err)
				}
			}
		}
		names[c.Name] = true
	}
	return cases, nil
}

// validateRemembered checks that every delta has one starting point and
// that a remembered one was set by an earlier step.
func validateRemembered(c WireCase) error {
	remembered := map[string]bool{}
	for i, step := range append([]WireCase{c}, c.Then...) {
		if step.Await != "" && i == 0 {
			return fmt.Errorf("await is for follow-up steps; the first step enters its mode")
		}
		for field, name := range step.FieldsRemembered {
			if !remembered[name] {
				return fmt.Errorf("field %q reads %q, which no earlier step remembers", field, name)
			}
		}
		if delta := step.WantDelta; delta != nil {
			if (delta.Before == "") == (delta.BeforeRemembered == "") {
				return fmt.Errorf("want_delta needs exactly one of before and before_remembered")
			}
			if delta.BeforeRemembered != "" && !remembered[delta.BeforeRemembered] {
				return fmt.Errorf("want_delta reads %q, which no earlier step remembers", delta.BeforeRemembered)
			}
		}
		for name := range step.Remember {
			remembered[name] = true
		}
	}
	return nil
}

func (c WireCase) operation() (protocol.Operation, error) {
	if c.Operation == "" {
		return protocol.Exec, nil
	}
	for _, op := range protocol.Operations {
		if op.Name == c.Operation && op.Name != protocol.Status.Name && op.Name != protocol.Exec.Name {
			return op, nil
		}
	}
	return protocol.Operation{}, fmt.Errorf("unknown operation %q", c.Operation)
}

func validateWire(c WireCase) error {
	op, err := c.operation()
	if err != nil {
		return err
	}
	switch op.Name {
	case protocol.EdenSave.Name, protocol.EdenSetAttribute.Name, protocol.EdenSetAttributes.Name, protocol.EdenConnect.Name, protocol.EdenRoles.Name, protocol.EdenMissionSet.Name, protocol.EdenPlace.Name,
		protocol.EdenDelete.Name, protocol.EdenGroup.Name, protocol.EdenAddWaypoint.Name:
		if !c.OwnMission {
			return fmt.Errorf("sends %s without own_mission", c.Operation)
		}
	}
	if (len(c.WantGreater) != 0 && len(c.WantGreater) != 2) || (len(c.WantDiffer) != 0 && len(c.WantDiffer) != 2) {
		return fmt.Errorf("want_greater and want_differ each name two fields")
	}
	return nil
}
