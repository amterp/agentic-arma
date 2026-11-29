package protocol

import (
	"encoding/json"
	"slices"
)

var (
	EdenAttributes    = read[EdenAttributesRequest, EdenAttributesReply]("eden_attributes", "aarma_fnc_edenAttributes", []Mode{Eden})
	EdenSetAttributes = operation[EdenSetAttributesRequest, EdenSetAttributesReply]("eden_set_attributes", "eden_set_attributes", "aarma_fnc_edenSetAttributes", []Mode{Eden})
	EdenConnect       = operation[EdenConnectRequest, EdenConnectReply]("eden_connect", "eden_connect", "aarma_fnc_edenConnect", []Mode{Eden})
	EdenConnections   = read[EdenConnectionsRequest, EdenConnectionsReply]("eden_connections", "aarma_fnc_edenConnections", []Mode{Eden})
	EdenRoles         = operation[EdenRolesRequest, EdenRolesReply]("eden_roles", "eden_roles", "aarma_fnc_edenRoles", []Mode{Eden})
	EdenMissionGet    = read[EdenMissionGetRequest, EdenMissionGetReply]("eden_mission_get", "aarma_fnc_edenMissionGet", []Mode{Eden})
	EdenMissionSet    = operation[EdenMissionSetRequest, EdenMissionSetReply]("eden_mission_set", "eden_mission_set", "aarma_fnc_edenMissionSet", []Mode{Eden})
)

const (
	MaxEdenAttributes    = 16
	MaxEdenAttributeName = 64
	WrongEdenKind        = "the entity is not of the Eden kind the request names"
	MaxEdenConnections   = 64
	MaxEdenRoles         = 64
	UnknownEdenEntity    = "at least one ID does not name an Eden entity"
	WrongConnectionKinds = "the connection does not join entities of these Eden kinds"
)

// ValidEdenAttributeNames reports whether names can be sent as one
// request's attributes.
func ValidEdenAttributeNames(names []string) bool {
	if len(names) == 0 || len(names) > MaxEdenAttributes {
		return false
	}
	for _, name := range names {
		if name == "" || len(name) > MaxEdenAttributeName {
			return false
		}
	}
	return true
}

type EdenAttributesRequest struct {
	Action
	EntityID   int      `json:"entity_id"`
	Attributes []string `json:"attributes"`
}

// EdenAttributesReply carries what an entity holds under each name asked
// for, in the order asked. A name the entity has no attribute for holds nil.
type EdenAttributesReply struct {
	Result
	Found     bool                `json:"found"`
	Kind      string              `json:"kind"`
	ClassName string              `json:"class_name"`
	Held      []EdenHeldAttribute `json:"held_attributes"`
}

type EdenHeldAttribute struct {
	Attribute string `json:"attribute"`
	Held      Value  `json:"held"`
}

func (held *EdenHeldAttribute) UnmarshalJSON(body []byte) error {
	type row EdenHeldAttribute
	return decodeEdenRecord(body, (*row)(held))
}

// EdenSetAttributesRequest writes Values under Attributes, pairwise and in
// order, as one step in the editor's history. Kind, when not empty, is the
// Eden kind the entity must have: the engine holds a trigger's attribute
// names on other kinds too, and would take the write.
type EdenSetAttributesRequest struct {
	Action
	EntityID   int               `json:"entity_id"`
	Kind       string            `json:"kind"`
	Attributes []string          `json:"attributes"`
	Values     []json.RawMessage `json:"values"`
}

type EdenSetAttributesReply struct {
	Result
	Found  bool               `json:"found"`
	Kind   string             `json:"kind"`
	Writes []EdenAttributeSet `json:"writes"`
}

// EdenAttributeSet is one write as EdenSetAttributeReply reports a single
// one. The engine's write command returns true for a value it then drops.
type EdenAttributeSet struct {
	Attribute string `json:"attribute"`
	Accepted  bool   `json:"accepted"`
	Received  Value  `json:"received"`
	Held      Value  `json:"held"`
}

func (set *EdenAttributeSet) UnmarshalJSON(body []byte) error {
	type row EdenAttributeSet
	return decodeEdenRecord(body, (*row)(set))
}

// EdenConnection is one way two Eden entities can be joined. The engine
// stores a connection of any name between any two entities, so the kinds
// each end may have are checked by the addon from this table.
type EdenConnection struct {
	Name, Class        string
	FromKinds, ToKinds []string
	MaxFrom            int
}

var joinable = []string{"object", "logic", "trigger", "waypoint"}

// EdenConnectionRules lists the connections a request may name. A trigger has
// one owner, so that connection takes one from end.
var EdenConnectionRules = []EdenConnection{
	{"sync", "Sync", joinable, joinable, MaxEdenGroupUnits},
	{"trigger_owner", "TriggerOwner", []string{"object", "group"}, []string{"trigger"}, 1},
	{"waypoint_activation", "WaypointActivation", []string{"waypoint"}, []string{"trigger"}, MaxEdenGroupUnits},
}

// EdenConnectionRule returns the rule for a connection's wire name.
func EdenConnectionRule(name string) (EdenConnection, bool) {
	for _, rule := range EdenConnectionRules {
		if rule.Name == name {
			return rule, true
		}
	}
	return EdenConnection{}, false
}

// EdenConnectRequest joins each of FromIDs to ToID, or with Remove takes
// those connections away, as one step in the editor's history.
type EdenConnectRequest struct {
	Action
	Connection string `json:"connection"`
	FromIDs    []int  `json:"from_ids"`
	ToID       int    `json:"to_id"`
	Remove     bool   `json:"remove"`
}

// Valid reports whether the request names a known connection and ends it
// can take: distinct IDs, none of them the to end.
func (request EdenConnectRequest) Valid() bool {
	rule, known := EdenConnectionRule(request.Connection)
	return known && ValidEdenID(request.ToID) && ValidEdenIDs(request.FromIDs) && len(request.FromIDs) <= rule.MaxFrom &&
		!slices.Contains(request.FromIDs, request.ToID)
}

type EdenConnectReply struct {
	Result
	ToKind string             `json:"to_kind"`
	Ends   []EdenConnectedEnd `json:"ends"`
}

// EdenConnectedEnd says whether one from end was joined to the to end
// before the request acted and after.
type EdenConnectedEnd struct {
	EntityID        int    `json:"entity_id,string"`
	Kind            string `json:"kind"`
	ConnectedBefore bool   `json:"connected_before"`
	ConnectedAfter  bool   `json:"connected_after"`
}

func (end *EdenConnectedEnd) UnmarshalJSON(body []byte) error {
	type row EdenConnectedEnd
	return decodeEdenRecord(body, (*row)(end))
}

type EdenConnectionsRequest struct {
	Action
	EntityID int `json:"entity_id"`
}

// EdenConnectionsReply lists what an entity is joined to, each connection
// under the engine's own class name. More says the list was cut.
type EdenConnectionsReply struct {
	Result
	Found       bool                `json:"found"`
	Kind        string              `json:"kind"`
	Connections []EdenConnectionRow `json:"connections"`
	More        bool                `json:"more"`
}

type EdenConnectionRow struct {
	Connection string `json:"connection"`
	EntityID   int    `json:"entity_id,string"`
	Kind       string `json:"kind"`
}

func (row *EdenConnectionRow) UnmarshalJSON(body []byte) error {
	type plain EdenConnectionRow
	return decodeEdenRecord(body, (*plain)(row))
}

// EdenRolesRequest sets which unit the player is and which units are
// playable, as one step in the editor's history. PlayerID -1 leaves the
// player as it is. With nothing asked it only reads.
type EdenRolesRequest struct {
	Action
	PlayerID       int   `json:"player_id"`
	PlayableIDs    []int `json:"playable_ids"`
	NotPlayableIDs []int `json:"not_playable_ids"`
}

// Valid reports whether the request's lists are present, short enough, and
// name each unit once across both.
func (request EdenRolesRequest) Valid() bool {
	named := append(slices.Clone(request.PlayableIDs), request.NotPlayableIDs...)
	for i, id := range named {
		if !ValidEdenID(id) || slices.Contains(named[:i], id) {
			return false
		}
	}
	return (request.PlayerID == -1 || ValidEdenID(request.PlayerID)) && request.PlayableIDs != nil && request.NotPlayableIDs != nil &&
		len(request.PlayableIDs) <= MaxEdenGroupUnits && len(request.NotPlayableIDs) <= MaxEdenGroupUnits
}

// EdenRolesReply lists the units the request names, then every other unit
// that is the player or playable, before the request acted and after.
// Making one unit the player clears it on the unit that was. More says a
// list was cut.
type EdenRolesReply struct {
	Result
	RolesBefore []EdenRole `json:"roles_before"`
	RolesAfter  []EdenRole `json:"roles_after"`
	More        bool       `json:"more"`
}

type EdenRole struct {
	EntityID int  `json:"entity_id,string"`
	Player   bool `json:"player"`
	Playable bool `json:"playable"`
}

func (role *EdenRole) UnmarshalJSON(body []byte) error {
	type row EdenRole
	return decodeEdenRecord(body, (*row)(role))
}

// EdenMissionSections are the sections of mission attributes a request may
// name. The editor has others: one holds multiplayer settings and one the
// user's own editor preferences, and neither is the mission's to set here.
var EdenMissionSections = []string{"Intel", "Scenario"}

// ValidEdenMissionNames reports whether sections and attributes pair up as
// one request's mission attributes.
func ValidEdenMissionNames(sections, attributes []string) bool {
	if len(sections) != len(attributes) || !ValidEdenAttributeNames(attributes) {
		return false
	}
	return !slices.ContainsFunc(sections, func(section string) bool { return !slices.Contains(EdenMissionSections, section) })
}

// EdenMissionGetRequest reads mission attributes, each named by a section
// and a name, pairwise.
type EdenMissionGetRequest struct {
	Action
	Sections   []string `json:"sections"`
	Attributes []string `json:"attributes"`
}

type EdenMissionGetReply struct {
	Result
	Held []EdenHeldMissionAttribute `json:"held_attributes"`
}

type EdenHeldMissionAttribute struct {
	Section   string `json:"section"`
	Attribute string `json:"attribute"`
	Held      Value  `json:"held"`
}

func (held *EdenHeldMissionAttribute) UnmarshalJSON(body []byte) error {
	type row EdenHeldMissionAttribute
	return decodeEdenRecord(body, (*row)(held))
}

// EdenMissionSetRequest writes mission attributes as one step in the
// editor's history and reads each back. The engine's write command returns
// nothing and ignores a name it does not know, so the reply has no
// accepted flag: what is held is the only answer.
type EdenMissionSetRequest struct {
	Action
	Sections   []string          `json:"sections"`
	Attributes []string          `json:"attributes"`
	Values     []json.RawMessage `json:"values"`
}

type EdenMissionSetReply struct {
	Result
	Writes []EdenMissionAttributeSet `json:"writes"`
}

type EdenMissionAttributeSet struct {
	Section   string `json:"section"`
	Attribute string `json:"attribute"`
	Received  Value  `json:"received"`
	Held      Value  `json:"held"`
}

func (set *EdenMissionAttributeSet) UnmarshalJSON(body []byte) error {
	type row EdenMissionAttributeSet
	return decodeEdenRecord(body, (*row)(set))
}
