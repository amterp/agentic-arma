package protocol

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"reflect"
)

const Version = "1"
const MaxTimeoutMs = 30_000

type Mode string

const (
	Eden       Mode = "eden"
	Preview    Mode = "preview"
	SinglePlay Mode = "single_player"
	Debrief    Mode = "debriefing"
)

func (m Mode) Supported() bool {
	switch m {
	case Eden, Preview, SinglePlay, Debrief:
		return true
	default:
		return false
	}
}

var AllModes = []Mode{Eden, Preview, SinglePlay, Debrief}

type Operation struct {
	Name string
	// Capability is the word the addon lists in its hello when it serves
	// this operation. No two operations share one.
	Capability string
	Handler    string
	// Modes are the game states the addon admits the operation in.
	Modes []Mode
	// Read marks an operation that changes nothing in the game, so a lost
	// reply leaves nothing in doubt.
	Read    bool
	Request reflect.Type
	Reply   reflect.Type
}

var Status = operation[HelloRequest, HelloReply]("hello", "status", "aarma_fnc_hello", AllModes)
var Exec = operation[ExecRequest, ExecReply]("exec", "exec", "aarma_fnc_execute", AllModes)

func operation[Request, Reply any](name, capability, handler string, modes []Mode) Operation {
	return Operation{Name: name, Capability: capability, Handler: handler, Modes: modes,
		Request: reflect.TypeFor[Request](), Reply: reflect.TypeFor[Reply]()}
}

func read[Request, Reply any](name, handler string, modes []Mode) Operation {
	op := operation[Request, Reply](name, name, handler, modes)
	op.Read = true
	return op
}

type Header struct {
	Version   string `json:"version"`
	Operation string `json:"operation"`
	ID        string `json:"id"`
}

func NewHeader(action Operation, id string) Header {
	return Header{Version: Version, Operation: action.Name, ID: id}
}

func (h Header) Check(expected Header) error {
	switch {
	case h.Operation != expected.Operation || h.ID != expected.ID:
		return errors.New("bridge reply does not match the request")
	case h.Version != expected.Version:
		return fmt.Errorf("bridge protocol mismatch: client %q, addon %q", expected.Version, h.Version)
	default:
		return nil
	}
}

type Generation struct {
	Process string `json:"game_generation"`
	Session string `json:"editor_generation"`
}

func (g Generation) Valid() bool { return g.Process != "" && g.Session != "" }

type HelloRequest struct {
	Header
}

type HelloReply struct {
	Header
	Generation
	Mode         Mode     `json:"mode"`
	Capabilities []string `json:"capabilities"`
	Paused       bool     `json:"paused"`
	// RecordingID names the playthrough recording the game is writing.
	RecordingID string `json:"recording_id,omitempty"`
}

// Action is what every request after the hello carries: the hello's ID, the
// generation it was written for, and what is left of its time.
type Action struct {
	Header
	Generation
	RemainingMs int `json:"remaining_ms"`
	Expect
}

// Expect is the editor state a request was written for. The addon compares
// each field that is present with its own value just before it acts, and
// does nothing when one differs. An addon that does not serve eden_state
// ignores these fields, so a client sends them only to one that does.
type Expect struct {
	MissionDir   *string `json:"expect_mission_dir,omitempty"`
	LoadSerial   *int    `json:"expect_load_serial,omitempty"`
	ChangeSerial *int    `json:"expect_change_serial,omitempty"`
	SaveCount    *int    `json:"expect_save_count,omitempty"`
}

// StateChanged is the rejection for a request whose Expect did not hold.
const StateChanged = "the editor is not in the state this request expected"

type ExecRequest struct {
	Action
	Script string `json:"script"`
}

const Completed = "completed"
const Rejected = "rejected"
const Aborted = "aborted"
const ResultTooLarge = "result_too_large"
const ErrorsUnavailable = "unavailable"
const ErrorsObserved = "observed"
const NoErrorsObserved = "none_observed"

type ScriptError struct {
	Message       string `json:"message"`
	File          string `json:"file"`
	Line          string `json:"line"`
	PositionBytes string `json:"position_bytes"`
}

type ExecReply struct {
	Header
	Outcome         string        `json:"outcome"`
	SQFType         string        `json:"sqf_type,omitempty"`
	Value           *string       `json:"value"`
	ScriptError     string        `json:"script_errors,omitempty"`
	Errors          []ScriptError `json:"errors,omitempty"`
	ErrorsTruncated bool          `json:"errors_truncated,omitempty"`
	Message         string        `json:"message,omitempty"`
}

func (r ExecReply) Validate() error {
	invalid := errors.New("bridge reply has an invalid execution result")
	if r.Outcome == Rejected {
		if r.Message != "" && r.Value == nil && r.SQFType == "" && r.ScriptError == "" && len(r.Errors) == 0 {
			return nil
		}
		return invalid
	}
	switch r.ScriptError {
	case ErrorsObserved:
		if len(r.Errors) == 0 && !r.ErrorsTruncated {
			return invalid
		}
	case ErrorsUnavailable, NoErrorsObserved:
		if len(r.Errors) != 0 || r.ErrorsTruncated {
			return invalid
		}
	default:
		return invalid
	}
	switch r.Outcome {
	case Completed:
		if r.SQFType != "" && (r.SQFType == "nil") == (r.Value == nil) {
			return nil
		}
	case Aborted, ResultTooLarge:
		if r.Value == nil {
			return nil
		}
	}
	return invalid
}

func Decode[T any](body []byte) (T, error) {
	var message T
	if body = bytes.TrimSpace(body); len(body) == 0 || body[0] != '{' {
		return message, errors.New("bridge message must be a JSON object")
	}
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&message); err != nil {
		return message, err
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		return message, errors.New("bridge message has trailing data")
	}
	return message, nil
}
