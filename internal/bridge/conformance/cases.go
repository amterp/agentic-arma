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
	WantGreater []string `json:"want_greater,omitempty"`
	// WantDiffer names two reply fields that must not be equal.
	WantDiffer []string `json:"want_differ,omitempty"`
	// OwnMission marks a case that may run only on a mission the run made
	// for itself: it changes or saves the open mission, sends a request
	// that would if the addon wrongly admitted it, or expects the fixture's
	// own contents.
	OwnMission bool `json:"own_mission,omitempty"`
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
		if c.Wire != nil && !c.Wire.OwnMission && (c.Wire.Operation == protocol.EdenSave.Name || c.Wire.Operation == protocol.EdenSetAttribute.Name) {
			return nil, fmt.Errorf("conformance case %q sends %s without own_mission", c.Name, c.Wire.Operation)
		}
		if c.Wire != nil && c.Wire.Operation != "" {
			if _, err := c.Wire.operation(); err != nil {
				return nil, fmt.Errorf("conformance case %q: %w", c.Name, err)
			}
			if (len(c.Wire.WantGreater) != 0 && len(c.Wire.WantGreater) != 2) || (len(c.Wire.WantDiffer) != 0 && len(c.Wire.WantDiffer) != 2) {
				return nil, fmt.Errorf("conformance case %q: want_greater and want_differ each name two fields", c.Name)
			}
		}
		names[c.Name] = true
	}
	return cases, nil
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
