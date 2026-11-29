package protocol

import "encoding/json"

var (
	EdenAttributes    = read[EdenAttributesRequest, EdenAttributesReply]("eden_attributes", "aarma_fnc_edenAttributes", []Mode{Eden})
	EdenSetAttributes = operation[EdenSetAttributesRequest, EdenSetAttributesReply]("eden_set_attributes", "eden_set_attributes", "aarma_fnc_edenSetAttributes", []Mode{Eden})
)

const (
	MaxEdenAttributes    = 16
	MaxEdenAttributeName = 64
	WrongEdenKind        = "the entity is not of the Eden kind the request names"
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
