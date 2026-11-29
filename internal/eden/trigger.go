// Package eden holds what was measured of the Eden editor's attributes:
// the names its script commands take, the values each holds, and what the
// engine does with a value it was not made for. The engine checks none of
// it, so the CLI checks before sending and the fake game follows the same
// tables.
package eden

import (
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/amterp/agentic-arma/internal/bridge/protocol"
)

// A trigger's attribute names, spelled as the engine reads them back.
const (
	TriggerSize            = "size3"
	TriggerRectangle       = "IsRectangle"
	TriggerRotation        = "rotation"
	TriggerActivation      = "ActivationBy"
	TriggerOwnerActivation = "activationByOwner"
	TriggerPresence        = "activationType"
	TriggerType            = "TriggerType"
	TriggerRepeatable      = "repeatable"
	TriggerCondition       = "condition"
	TriggerOnActivation    = "onActivation"
	TriggerOnDeactivation  = "onDeactivation"
	TriggerTimer           = "timeout"
	// The engine's own spelling.
	TriggerInterruptable = "interuptable"
	TriggerText          = "text"
	TriggerInterval      = "triggerInterval"
	TriggerServerOnly    = "isServerOnly"
	// The condition for the trigger's sounds and effects. The engine
	// overwrites it with the type's text whenever the type is written.
	TriggerEffectCondition = "effectCondition"
)

// TriggerAttributes is every trigger attribute the trigger command reads,
// in the order it shows them.
var TriggerAttributes = []string{TriggerSize, TriggerRectangle, TriggerRotation, TriggerActivation, TriggerOwnerActivation,
	TriggerPresence, TriggerType, TriggerRepeatable, TriggerCondition, TriggerOnActivation, TriggerOnDeactivation,
	TriggerTimer, TriggerInterruptable, TriggerText}

// Words pairs the word a command takes with the value the engine holds.
type Words [][2]string

// Engine returns the engine's value for a command's word.
func (w Words) Engine(word string) (string, bool) {
	for _, pair := range w {
		if pair[0] == word {
			return pair[1], true
		}
	}
	return "", false
}

// Word returns the command's word for an engine value, or the value itself
// when the commands have no word for it.
func (w Words) Word(engine string) string {
	for _, pair := range w {
		if strings.EqualFold(pair[1], engine) {
			return pair[0]
		}
	}
	return engine
}

func (w Words) Names() []string {
	names := make([]string, len(w))
	for i, pair := range w {
		names[i] = pair[0]
	}
	return names
}

var (
	Activations = Words{{"none", "NONE"}, {"anyone", "ANY"}, {"west", "WEST"}, {"east", "EAST"}, {"independent", "GUER"},
		{"civilian", "CIV"}, {"any-player", "ANYPLAYER"}, {"seized-by-west", "WEST SEIZED"}, {"seized-by-east", "EAST SEIZED"},
		{"seized-by-independent", "GUER SEIZED"}, {"radio-alpha", "ALPHA"}, {"radio-bravo", "BRAVO"}, {"radio-charlie", "CHARLIE"},
		{"radio-delta", "DELTA"}, {"radio-echo", "ECHO"}, {"radio-foxtrot", "FOXTROT"}, {"radio-golf", "GOLF"},
		{"radio-hotel", "HOTEL"}, {"radio-india", "INDIA"}, {"radio-juliet", "JULIET"}}
	// OwnerActivations apply to a trigger that has an owner.
	OwnerActivations = Words{{"none", "NONE"}, {"owner", "VEHICLE"}, {"whole-group", "GROUP"}, {"group-leader", "LEADER"},
		{"any-group-member", "MEMBER"}}
	TriggerTypes = Words{{"none", "NONE"}, {"guarded-by-west", "WEST G"}, {"guarded-by-east", "EAST G"},
		{"guarded-by-independent", "GUER G"}, {"switch", "SWITCH"}, {"end1", "END1"}, {"end2", "END2"}, {"end3", "END3"},
		{"end4", "END4"}, {"end5", "END5"}, {"end6", "END6"}, {"lose", "LOOSE"}}
	// Presences are held as their index.
	Presences = []string{"present", "not-present", "detected-by-west", "detected-by-east", "detected-by-independent", "detected-by-civilian"}
)

// engineOnly are values the engine holds that the commands offer no word for.
var engineOnly = map[string][]string{
	TriggerActivation:      {"LOGIC", "STATIC", "VEHICLE", "GROUP", "LEADER", "MEMBER"},
	TriggerOwnerActivation: {"STATIC"},
}

func text(value string) protocol.Value { return protocol.Value{Kind: "s", Text: value} }
func flag(value bool) protocol.Value   { return protocol.Value{Kind: "b", Bool: value} }
func triple(a, b, c float32) protocol.Value {
	return protocol.Value{Kind: "a", Items: []protocol.Value{protocol.Number(a), protocol.Number(b), protocol.Number(c)}}
}

// Unlimited is the height a trigger's area holds when it has no height limit.
const Unlimited = -1

// TriggerDefaults is what a newly placed trigger holds.
func TriggerDefaults() map[string]protocol.Value {
	return map[string]protocol.Value{
		TriggerSize: triple(0, 0, Unlimited), TriggerRectangle: flag(false), TriggerRotation: protocol.Number(0),
		TriggerActivation: text("NONE"), TriggerOwnerActivation: text("VEHICLE"), TriggerPresence: protocol.Number(0),
		TriggerType: text("NONE"), TriggerRepeatable: flag(false), TriggerServerOnly: flag(false),
		TriggerCondition: text("this"), TriggerOnActivation: text(""), TriggerOnDeactivation: text(""),
		TriggerTimer: triple(0, 0, 0), TriggerInterruptable: flag(false), TriggerText: text(""),
		TriggerInterval: protocol.Number(0.5), TriggerEffectCondition: text("true"),
	}
}

// Garbage stands for the uninitialized numbers the engine holds after an
// array attribute is given a value of another shape.
var Garbage = protocol.Value{Kind: "other", Type: "ARRAY", Text: "uninitialized numbers"}

// HeldTrigger is what the engine holds after a trigger's attribute is
// written with value, and whether the trigger has that attribute at all.
// hasOwner is whether a unit or group owns the trigger.
func HeldTrigger(attribute string, value protocol.Value, hasOwner bool) (protocol.Value, bool) {
	numbers := func() ([]float64, bool) {
		if value.Kind != "a" || len(value.Items) != 3 {
			return nil, false
		}
		out := make([]float64, 3)
		for i, item := range value.Items {
			n, err := strconv.ParseFloat(item.Text, 64)
			if item.Kind != "n" || err != nil {
				return nil, false
			}
			out[i] = n
		}
		return out, true
	}
	word := func(words Words, fallback string) protocol.Value {
		upper := strings.ToUpper(value.Text)
		if _, known := words.Engine(words.Word(upper)); value.Kind == "s" && (known || slices.Contains(engineOnly[attribute], upper)) {
			return text(upper)
		}
		return text(fallback)
	}
	number := func() (float64, bool) {
		n, err := strconv.ParseFloat(value.Text, 64)
		return n, value.Kind == "n" && err == nil
	}
	switch attribute {
	case TriggerSize:
		n, ok := numbers()
		if !ok {
			return Garbage, true
		}
		return triple(float32(math.Max(0, n[0])), float32(math.Max(0, n[1])), float32(n[2])), true
	case TriggerTimer:
		n, ok := numbers()
		if !ok {
			return Garbage, true
		}
		return triple(float32(n[0]), float32(n[1]), float32(n[2])), true
	case TriggerRectangle, TriggerRepeatable, TriggerInterruptable, TriggerServerOnly:
		return flag(value.Kind == "b" && value.Bool), true
	case TriggerActivation:
		return word(Activations, "NONE"), true
	case TriggerOwnerActivation:
		if !hasOwner {
			return text("VEHICLE"), true
		}
		return word(OwnerActivations, "NONE"), true
	case TriggerType:
		if value.Kind == "s" && strings.EqualFold(value.Text, "WIN") {
			return text("END1"), true
		}
		return word(TriggerTypes, "NONE"), true
	case TriggerPresence:
		n, ok := number()
		if !ok {
			return protocol.Number(0), true
		}
		return protocol.Number(float32(math.Min(float64(len(Presences)-1), math.Max(0, math.Trunc(n))))), true
	case TriggerCondition, TriggerOnActivation, TriggerOnDeactivation, TriggerText, TriggerEffectCondition:
		if value.Kind != "s" {
			return text(""), true
		}
		return value, true
	case TriggerRotation, TriggerInterval:
		if n, ok := number(); ok {
			return protocol.Number(float32(n)), true
		}
		return protocol.Number(0), true
	}
	return protocol.Value{Kind: "nil"}, false
}
