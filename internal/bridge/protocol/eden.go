package protocol

import (
	"encoding/json"
	"fmt"
	"math"
	"reflect"
	"slices"
	"strconv"
)

var (
	EdenScene       = read[EdenSceneRequest, EdenPageReply]("eden_scene", "aarma_fnc_edenScene", []Mode{Eden})
	EdenWaypoints   = read[EdenWaypointsRequest, EdenPageReply]("eden_waypoints", "aarma_fnc_edenWaypoints", []Mode{Eden})
	EdenPlace       = operation[EdenPlaceRequest, EdenCreateReply]("eden_place", "eden_place", "aarma_fnc_edenCreate", []Mode{Eden})
	EdenDelete      = operation[EdenDeleteRequest, EdenDeleteReply]("eden_delete", "eden_delete", "aarma_fnc_edenDelete", []Mode{Eden})
	EdenGroup       = operation[EdenGroupRequest, EdenGroupReply]("eden_group", "eden_group", "aarma_fnc_edenGroup", []Mode{Eden})
	EdenAddWaypoint = operation[EdenAddWaypointRequest, EdenCreateReply]("eden_add_waypoint", "eden_add_waypoint", "aarma_fnc_edenCreate", []Mode{Eden})
)

// An Eden ID must round-trip through an engine number without losing integer precision.
const MaxEdenID = 1 << 24

const (
	MaxEdenPage       = 32
	MaxEdenGroupUnits = 16
	UnknownEdenGroup  = "no Eden group has this ID"
	UnknownEdenUnit   = "at least one ID does not name an Eden unit"
	UnknownEdenClass  = "the class is unavailable for this Eden entity kind"
	UnknownWaypoint   = "the continuation waypoint is not in this Eden group"
)

// EdenKinds follows the engine's entity lists, with an empty slot for
// layers. This keeps scene reads and write counts on the same definitions.
var EdenKinds = []string{"object", "group", "trigger", "logic", "waypoint", "marker", "", "comment"}

var EdenPlaceKinds = []string{"object", "trigger", "logic", "marker"}

func ValidEdenID(id int) bool { return id >= 0 && id <= MaxEdenID }

func ValidEdenIDs(ids []int) bool {
	if len(ids) == 0 || len(ids) > MaxEdenGroupUnits {
		return false
	}
	for i, id := range ids {
		if !ValidEdenID(id) || slices.Contains(ids[:i], id) {
			return false
		}
	}
	return true
}

type EdenPageRequest struct {
	AfterID int `json:"after_id"`
	Limit   int `json:"limit"`
}

func (p EdenPageRequest) Valid() bool {
	return (p.AfterID == -1 || ValidEdenID(p.AfterID)) && p.Limit >= 1 && p.Limit <= MaxEdenPage
}

type EdenSceneRequest struct {
	Action
	EdenPageRequest
	Kind string `json:"kind"`
}

type EdenWaypointsRequest struct {
	Action
	EdenPageRequest
	GroupID int `json:"group_id"`
}

type EdenPageReply struct {
	Result
	Entities []EdenEntity `json:"entities"`
	More     bool         `json:"more"`
}

type EdenEntity struct {
	EntityID     int    `json:"entity_id,string"`
	Kind         string `json:"kind"`
	LayerID      int    `json:"layer_id,string"`
	Name         string `json:"name"`
	ClassName    string `json:"class_name"`
	PositionATLM Value  `json:"position_atl_m"`
	GroupID      int    `json:"group_id,string"`
	Index        int    `json:"index,string"`
}

func (entity *EdenEntity) UnmarshalJSON(body []byte) error {
	type row EdenEntity
	if err := decodeEdenRecord(body, (*row)(entity)); err != nil {
		return err
	}
	if !ValidEdenID(entity.EntityID) || !oneOfEdenKinds(entity.Kind) ||
		(entity.PositionATLM.Kind != "nil" && !edenPositionValue(entity.PositionATLM)) {
		return fmt.Errorf("invalid Eden entity %d", entity.EntityID)
	}
	return nil
}

func oneOfEdenKinds(kind string) bool { return kind != "" && slices.Contains(EdenKinds, kind) }

func edenPositionValue(value Value) bool {
	if value.Kind != "a" || len(value.Items) != 3 {
		return false
	}
	for _, axis := range value.Items {
		n, err := strconv.ParseFloat(axis.Text, 32)
		if axis.Kind != "n" || err != nil || math.IsNaN(n) || math.IsInf(n, 0) {
			return false
		}
	}
	return true
}

// EdenPosition decodes three finite coordinates before any operation is sent.
func EdenPosition(raw json.RawMessage) (Value, error) {
	position, err := Received(raw)
	if err != nil || !edenPositionValue(position) {
		return Value{}, fmt.Errorf("position must be three finite coordinates in meters above terrain")
	}
	return position, nil
}

type EdenPlaceRequest struct {
	Action
	Kind         string          `json:"kind"`
	ClassName    string          `json:"class_name"`
	PositionATLM json.RawMessage `json:"position_atl_m"`
	// Crewed places a vehicle with the crew its class defines, each one
	// an Eden entity of its own. It applies to objects only.
	Crewed bool `json:"crewed"`
}

type EdenAddWaypointRequest struct {
	Action
	GroupID      int             `json:"group_id"`
	ClassName    string          `json:"class_name"`
	PositionATLM json.RawMessage `json:"position_atl_m"`
}

type EdenDeleteRequest struct {
	Action
	EntityID int `json:"entity_id"`
}

type EdenGroupRequest struct {
	Action
	GroupID int   `json:"group_id"`
	UnitIDs []int `json:"unit_ids"`
}

type EdenCounts struct {
	CountsBefore map[string]int `json:"counts_before"`
	CountsAfter  map[string]int `json:"counts_after"`
}

type EdenCreateReply struct {
	Result
	EdenCounts
	CreatedID int          `json:"created_id,string"`
	Entities  []EdenEntity `json:"entities"`
	// Crew is the units a crewed placement brought, in the engine's order
	// of seats.
	Crew []EdenEntity `json:"crew"`
}

type EdenDeleteReply struct {
	Result
	EdenCounts
	FoundBefore bool           `json:"found_before"`
	FoundAfter  bool           `json:"found_after"`
	Kind        string         `json:"kind"`
	SourceGroup []EdenGroupRef `json:"source_groups"`
}

type EdenGroupReply struct {
	Result
	EdenCounts
	Units       []EdenMembership `json:"units"`
	SourceGroup []EdenGroupRef   `json:"source_groups"`
}

type EdenMembership struct {
	EntityID int  `json:"entity_id,string"`
	GroupID  int  `json:"group_id,string"`
	Found    bool `json:"found"`
}

func (membership *EdenMembership) UnmarshalJSON(body []byte) error {
	type row EdenMembership
	return decodeEdenRecord(body, (*row)(membership))
}

type EdenGroupRef struct {
	GroupID int  `json:"group_id,string"`
	Found   bool `json:"found"`
}

func (group *EdenGroupRef) UnmarshalJSON(body []byte) error {
	type row EdenGroupRef
	return decodeEdenRecord(body, (*row)(group))
}

func decodeEdenRecord(data []byte, row any) error {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil {
		return err
	}
	names := FieldNames(reflect.TypeOf(row).Elem())
	if len(fields) != len(names) {
		return fmt.Errorf("Eden record has %d fields, want %d", len(fields), len(names))
	}
	for _, name := range names {
		if raw, ok := fields[name]; !ok || string(raw) == "null" {
			return fmt.Errorf("Eden record is missing %q", name)
		}
	}
	return json.Unmarshal(data, row)
}
