package protocol

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strconv"
	"strings"
)

// Operations is every operation the addon serves, in the order its
// capabilities are listed.
var Operations = []Operation{Status, Exec, EdenMission, EdenSave, EdenSetAttribute, Screenshot,
	PreviewStart, PreviewState, MissionEnd, DebriefingClose, EdenScene, EdenWaypoints, EdenPlace, EdenDelete, EdenGroup, EdenAddWaypoint,
	EdenState, EdenOpenMission, GameInfo, ConfigClasses, FunctionHeads,
	PreviewOrigin, EdenAttributes, EdenSetAttributes, EdenConnect, EdenConnections, EdenRoles,
	EdenMissionGet, EdenMissionSet, MissionEnding, WatchAlive, Say, MusicTracks, CameraScreenshot}

var (
	EdenMission      = read[ActionRequest, EdenMissionReply]("eden_mission", "aarma_fnc_edenMission", []Mode{Eden})
	EdenSave         = operation[ActionRequest, EdenSaveReply]("eden_save", "eden_save", "aarma_fnc_edenSave", []Mode{Eden})
	EdenSetAttribute = operation[EdenSetAttributeRequest, EdenSetAttributeReply]("eden_set_attribute", "eden_set_attribute", "aarma_fnc_edenSetAttribute", []Mode{Eden})
	Screenshot       = operation[ScreenshotRequest, ScreenshotReply]("screenshot", "screenshot", "aarma_fnc_screenshot", AllModes)
	CameraScreenshot = operation[CameraScreenshotRequest, ScreenshotReply]("screenshot_camera", "screenshot_camera", "aarma_fnc_screenshotCamera", []Mode{Preview, SinglePlay})
	PreviewStart     = operation[ActionRequest, PreviewStartReply]("preview_start", "preview_start", "aarma_fnc_previewStart", []Mode{Eden})
	PreviewState     = read[ActionRequest, PreviewStateReply]("preview_state", "aarma_fnc_previewState", []Mode{Preview, Debrief})
	PreviewOrigin    = read[ActionRequest, PreviewOriginReply]("preview_origin", "aarma_fnc_previewOrigin", []Mode{Preview, Debrief})
	MissionEnd       = operation[PreviewRequest, MissionEndReply]("mission_end", "mission_end", "aarma_fnc_missionEnd", []Mode{Preview})
	MissionEnding    = read[ActionRequest, MissionEndingReply]("mission_ending", "aarma_fnc_missionEnding", []Mode{Eden, Preview, Debrief})
	DebriefingClose  = operation[PreviewRequest, Result]("debriefing_close", "debriefing_close", "aarma_fnc_debriefingClose", []Mode{Debrief})
	EdenState        = read[ActionRequest, EdenStateReply]("eden_state", "aarma_fnc_edenState", []Mode{Eden})
	EdenOpenMission  = operation[EdenOpenMissionRequest, EdenOpenMissionReply]("eden_open_mission", "eden_open_mission", "aarma_fnc_edenOpenMission", []Mode{Eden})
	WatchAlive       = operation[ActionRequest, WatchAliveReply]("watch_alive", "watch_alive", "aarma_fnc_watchAlive", AllModes)
)

// WatchAliveSeconds is how long after a watch_alive request the game goes
// on telling the player that an agent is watching. It covers an agent that
// polls: it reads a request, acts on it and asks again, and the player's
// next message in that gap should not be told nobody is there.
const WatchAliveSeconds = 60

// WatchAliveReply names the recording the game is writing, or none.
type WatchAliveReply struct {
	Result
	RecordingID string `json:"recording_id"`
}

// ActionRequest is the request of an operation that takes no arguments.
type ActionRequest struct {
	Action
}

// Result is what every reply to a typed operation carries. A rejected
// operation did nothing and carries only its reason.
type Result struct {
	Header
	Outcome string `json:"outcome"`
	Message string `json:"message,omitempty"`
}

type EdenMissionReply struct {
	Result
	MissionName string `json:"mission_name"`
	World       string `json:"world"`
	// MissionDir is the folder Eden saves into, as the engine spells it.
	// It is empty for a mission that has never been saved.
	MissionDir string `json:"mission_dir"`
	SaveCount  int    `json:"save_count"`
}

// EdenStateReply is what the addon knows about the mission Eden holds, from
// counting Eden's own events.
type EdenStateReply struct {
	Result
	MissionDir  string `json:"mission_dir"`
	ProfileName string `json:"profile_name"`
	SaveCount   int    `json:"save_count"`
	// LoadSerial rises each time Eden loads or starts a mission.
	LoadSerial int `json:"load_serial"`
	// ChangeSerial rises with every change to the mission in the editor.
	// CleanSerial is its value at the last load or save, so the two are
	// equal exactly when Eden holds what the mission file holds.
	ChangeSerial int `json:"change_serial"`
	CleanSerial  int `json:"clean_serial"`
}

// EdenOpenMissionRequest names a mission the way the engine's own loader
// takes it: a folder inside the profile's missions folder, written
// "missions\Name.Terrain". The engine refuses any other form.
type EdenOpenMissionRequest struct {
	Action
	Scenario string `json:"scenario"`
}

// EdenOpenMissionReply carries what the engine's loader returned. True
// means it took the request; the load itself happens after the reply.
type EdenOpenMissionReply struct {
	Result
	Accepted bool `json:"accepted"`
}

// EdenSaveReply carries the addon's count of Eden's own mission-saved
// events, read just before and just after the save action.
type EdenSaveReply struct {
	Result
	SaveCountBefore int `json:"save_count_before"`
	SaveCountAfter  int `json:"save_count_after"`
}

type EdenSetAttributeRequest struct {
	Action
	EntityID  int             `json:"entity_id"`
	Attribute string          `json:"attribute"`
	Value     json.RawMessage `json:"value"`
}

type EdenSetAttributeReply struct {
	Result
	Found bool `json:"found"`
	// Accepted is what the engine's write command returned. The engine
	// returns true for writes it then ignores, so it proves nothing alone.
	Accepted bool `json:"accepted"`
	// Received is the value as the engine decoded it; Held is what the
	// entity holds after the write.
	Received Value `json:"received"`
	Held     Value `json:"held"`
}

type ScreenshotRequest struct {
	Action
	FileName string `json:"file_name"`
}

const CameraWarningMs = 1000

const (
	CameraViewUnavailable = "the player must be in a normal unpaused view for an agent camera screenshot"
	CameraWarningDeadline = "the screenshot deadline leaves no time to warn the player"
	CameraSceneChanged    = "the mission changed before the screenshot finished"
)

type CameraScreenshotRequest struct {
	ScreenshotRequest
	CameraPositionASLM json.RawMessage `json:"camera_position_asl_m"`
	AimAtASLM          json.RawMessage `json:"aim_at_asl_m"`
}

func CameraPoint(raw json.RawMessage) ([3]float32, bool) {
	var axes []*float32
	if err := json.Unmarshal(raw, &axes); err != nil || len(axes) != 3 || slices.Contains(axes, nil) {
		return [3]float32{}, false
	}
	return [3]float32{*axes[0], *axes[1], *axes[2]}, true
}

type ScreenshotReply struct {
	Result
	Accepted bool `json:"accepted"`
	// ProfileName is the game profile whose Screenshots folder the file goes to.
	ProfileName string `json:"profile_name"`
}

// PreviewStartReply carries the serial of the last preview before this
// one, so the preview this request starts is the next.
type PreviewStartReply struct {
	Result
	PreviewSerial int `json:"preview_serial"`
}

type PreviewStateReply struct {
	Result
	PreviewSerial int  `json:"preview_serial"`
	FromEditor    bool `json:"from_editor"`
	ClockStarted  bool `json:"clock_started"`
}

// PreviewOriginReply says which request started the running preview.
// StartRequestID is the ID of a preview_start request only when Eden
// announced the preview while that request's own start call was running;
// it is empty for a preview started any other way.
type PreviewOriginReply struct {
	Result
	PreviewSerial  int    `json:"preview_serial"`
	StartRequestID string `json:"start_request_id"`
}

// PreviewRequest names the preview it was written for, so it cannot act on
// a later one.
type PreviewRequest struct {
	Action
	PreviewSerial int `json:"preview_serial"`
}

// MissionEndReply with Ended false means nothing ran: the mission's clock
// had not started, and ending a preview then leaves it stuck.
type MissionEndReply struct {
	Result
	Ended        bool `json:"ended"`
	ClockStarted bool `json:"clock_started"`
	// DeathScreenClosed means the player was dead and the game was showing
	// its death screen, which holds the mission open against an ending. The
	// addon closed that screen instead, and the game then returns to the
	// editor with no debriefing.
	DeathScreenClosed bool `json:"death_screen_closed"`
}

// MissionEndingReply is what the game knows about how a mission ended. It
// has two parts, because the engine ends a mission in two ways.
//
// A mission that ends as completed raises the engine's Ended event, and the
// addon keeps what the event said with the preview it happened in: the
// Ended fields. They outlive the preview, so they are also served in the
// editor, and they name their preview so that one preview's ending is never
// read as another's. EndedSerial is 0 when no preview has ended that way.
//
// A mission that ends as failed raises no event and shows no debriefing:
// the game stays in the mission on its mission-failed screen. EndType and
// Failed are the engine's own account of the mission the game is in now
// (the missionEnd command), which is the only place a failure shows.
// EndType is empty while the mission has not ended. It is "KILLED", with
// Failed false, after the player's death, which does not end the mission.
type MissionEndingReply struct {
	Result
	PreviewSerial  int    `json:"preview_serial"`
	EndedSerial    int    `json:"ended_serial"`
	EndedRequestID string `json:"ended_request_id"`
	EndedEndType   string `json:"ended_end_type"`
	// EndedTimeS is the mission clock at the event, as `time toFixed 3`.
	EndedTimeS string `json:"ended_time_s"`
	EndType    string `json:"end_type"`
	Failed     bool   `json:"failed"`
	// MissionTimeS is the mission clock now, as `time toFixed 3`.
	MissionTimeS string `json:"mission_time_s"`
}

// Value is one engine value as the addon reports it. Numbers travel as
// decimal text because the engine's JSON encoder rounds them to six digits.
type Value struct {
	Kind  string // "s", "b", "n", "a", "nil" or "other"
	Text  string // the string, the number's decimal text, or the text of an "other"
	Bool  bool
	Items []Value
	Type  string // the engine's type name of an "other"
}

func (v Value) MarshalJSON() ([]byte, error) {
	switch v.Kind {
	case "s", "n":
		return json.Marshal([]any{v.Kind, v.Text})
	case "b":
		return json.Marshal([]any{v.Kind, v.Bool})
	case "a":
		items := v.Items
		if items == nil {
			items = []Value{}
		}
		return json.Marshal([]any{v.Kind, items})
	case "nil":
		return json.Marshal([]any{v.Kind})
	case "other":
		return json.Marshal([]any{v.Kind, v.Type, v.Text})
	}
	return nil, fmt.Errorf("unknown value kind %q", v.Kind)
}

func (v *Value) UnmarshalJSON(data []byte) error {
	invalid := fmt.Errorf("bridge value %s is not a tagged value", data)
	var parts []json.RawMessage
	if err := json.Unmarshal(data, &parts); err != nil || len(parts) == 0 {
		return invalid
	}
	*v = Value{}
	if json.Unmarshal(parts[0], &v.Kind) != nil {
		return invalid
	}
	arguments := map[string]int{"s": 1, "n": 1, "b": 1, "a": 1, "nil": 0, "other": 2}
	if want, known := arguments[v.Kind]; !known || len(parts) != want+1 {
		return invalid
	}
	var err error
	switch v.Kind {
	case "s", "n":
		err = json.Unmarshal(parts[1], &v.Text)
	case "b":
		err = json.Unmarshal(parts[1], &v.Bool)
	case "a":
		if err = json.Unmarshal(parts[1], &v.Items); v.Items == nil {
			err = invalid
		}
	case "other":
		if err = json.Unmarshal(parts[1], &v.Type); err == nil {
			err = json.Unmarshal(parts[2], &v.Text)
		}
	}
	if err != nil {
		return invalid
	}
	return nil
}

// DecodeReply decodes the reply to a typed operation. A completed reply must
// carry every field of its type, so a field the addon left out cannot pass
// for a zero value; any other outcome must carry none of them.
func DecodeReply[T any](body []byte) (T, Result, error) {
	var reply T
	result, err := DecodeReplyInto(body, &reply)
	return reply, result, err
}

// DecodeReplyInto is DecodeReply for a reply type known only at run time.
// reply is a pointer to a reply struct.
func DecodeReplyInto(body []byte, reply any) (Result, error) {
	var result Result
	if trimmed := bytes.TrimSpace(body); len(trimmed) == 0 || trimmed[0] != '{' {
		return result, errors.New("bridge message must be a JSON object")
	}
	var present map[string]json.RawMessage
	if err := json.Unmarshal(body, &present); err != nil {
		return result, err
	}
	if err := json.Unmarshal(body, &result); err != nil {
		return result, err
	}
	typ := reflect.TypeOf(reply).Elem()
	switch result.Outcome {
	case Completed:
		decoder := json.NewDecoder(bytes.NewReader(body))
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(reply); err != nil {
			return result, err
		}
		for _, field := range jsonFields(typ) {
			raw, ok := present[field.name]
			if !field.optional && (!ok || bytes.Equal(bytes.TrimSpace(raw), []byte("null"))) {
				return result, fmt.Errorf("bridge reply is missing %q", field.name)
			}
		}
	case Rejected, ResultTooLarge:
		if result.Message == "" {
			return result, errors.New("bridge reply gives no reason for its outcome")
		}
		shared := FieldNames(reflect.TypeFor[Result]())
		for name := range present {
			if !slices.Contains(shared, name) {
				return result, fmt.Errorf("bridge reply with outcome %q carries %q", result.Outcome, name)
			}
		}
	default:
		return result, fmt.Errorf("bridge reply has unknown outcome %q", result.Outcome)
	}
	return result, nil
}

type jsonField struct {
	name     string
	optional bool
}

func jsonFields(typ reflect.Type) []jsonField {
	var fields []jsonField
	for _, field := range reflect.VisibleFields(typ) {
		if tag, ok := field.Tag.Lookup("json"); ok {
			name, options, _ := strings.Cut(tag, ",")
			fields = append(fields, jsonField{name, strings.Contains(options, "omitempty")})
		}
	}
	return fields
}

// FieldNames lists the JSON field names of a request or reply type.
func FieldNames(typ reflect.Type) []string {
	var names []string
	for _, field := range jsonFields(typ) {
		names = append(names, field.name)
	}
	return names
}

// Messages the addon rejects a typed operation with.
const (
	WrongMode        = "operation is not available in this game state"
	InvalidArguments = "invalid arguments"
	WrongPreview     = "preview serial does not match the current preview"
	NotEditorPreview = "not a preview started from the editor"
)

// Received is a JSON value as the engine holds it once decoded: numbers
// become 32-bit floats. It accepts strings, booleans, numbers and arrays
// of those.
func Received(raw json.RawMessage) (Value, error) {
	var decoded any
	if err := json.Unmarshal(raw, &decoded); err != nil {
		return Value{}, err
	}
	return received(decoded)
}

func received(decoded any) (Value, error) {
	switch value := decoded.(type) {
	case string:
		return Value{Kind: "s", Text: value}, nil
	case bool:
		return Value{Kind: "b", Bool: value}, nil
	case float64:
		return Number(float32(value)), nil
	case []any:
		items := make([]Value, 0, len(value))
		for _, element := range value {
			item, err := received(element)
			if err != nil {
				return Value{}, err
			}
			items = append(items, item)
		}
		return Value{Kind: "a", Items: items}, nil
	}
	return Value{}, errors.New("a value must be a string, a boolean, a number, or an array of those")
}

// Number renders a number the way the addon does, with the engine's
// fixed 20 decimals.
func Number(value float32) Value {
	return Value{Kind: "n", Text: strconv.FormatFloat(float64(value), 'f', 20, 64)}
}

// Equal reports whether two values are the same engine value. Numbers are
// compared as the 32-bit floats the engine holds.
func (v Value) Equal(other Value) bool {
	if v.Kind != other.Kind {
		return false
	}
	switch v.Kind {
	case "n":
		a, errA := strconv.ParseFloat(v.Text, 32)
		b, errB := strconv.ParseFloat(other.Text, 32)
		return errA == nil && errB == nil && float32(a) == float32(b)
	case "a":
		return slices.EqualFunc(v.Items, other.Items, Value.Equal)
	}
	return v.Text == other.Text && v.Bool == other.Bool && v.Type == other.Type
}

// Display is the value as plain JSON for a person or an agent to read:
// numbers in their shortest form that still names the same 32-bit float.
func (v Value) Display() any {
	switch v.Kind {
	case "s":
		return v.Text
	case "b":
		return v.Bool
	case "n":
		parsed, err := strconv.ParseFloat(v.Text, 32)
		if err != nil {
			return v.Text
		}
		return json.Number(strconv.FormatFloat(parsed, 'f', -1, 32))
	case "a":
		items := make([]any, 0, len(v.Items))
		for _, item := range v.Items {
			items = append(items, item.Display())
		}
		return items
	case "other":
		return map[string]string{"sqf_type": v.Type, "text": v.Text}
	}
	return nil
}
