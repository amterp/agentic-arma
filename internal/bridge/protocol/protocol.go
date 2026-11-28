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

type Operation struct {
	Name    string
	Command string
	Handler string
	Request reflect.Type
	Reply   reflect.Type
}

var Status = operation[HelloRequest, HelloReply]("hello", "status", "aarma_fnc_hello")
var Exec = operation[ExecRequest, ExecReply]("exec", "exec", "aarma_fnc_execute")

func operation[Request, Reply any](name, command, handler string) Operation {
	return Operation{name, command, handler, reflect.TypeFor[Request](), reflect.TypeFor[Reply]()}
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
}

type ExecRequest struct {
	Header
	Generation
	RemainingMs int    `json:"remaining_ms"`
	Script      string `json:"script"`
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
