package eden

import (
	"slices"
	"testing"

	"github.com/amterp/agentic-arma/internal/bridge/protocol"
)

// Every value a command can send must be one the engine holds unchanged,
// or the command would report a mismatch for its own word.
func TestEveryCommandWordIsHeldAsSent(t *testing.T) {
	for attribute, words := range map[string]Words{TriggerActivation: Activations, TriggerOwnerActivation: OwnerActivations, TriggerType: TriggerTypes} {
		for _, pair := range words {
			held, known := HeldTrigger(attribute, text(pair[1]), true)
			if !known || !held.Equal(text(pair[1])) {
				t.Errorf("%s given %q for the word %q holds %v", attribute, pair[1], pair[0], held.Display())
			}
			if words.Word(pair[1]) != pair[0] {
				t.Errorf("%s reads %q back as %q, want %q", attribute, pair[1], words.Word(pair[1]), pair[0])
			}
		}
	}
	for index := range Presences {
		sent := protocol.Number(float32(index))
		if held, _ := HeldTrigger(TriggerPresence, sent, false); !held.Equal(sent) {
			t.Errorf("presence %d holds %v", index, held.Display())
		}
	}
}

func TestEveryTriggerAttributeHasADefault(t *testing.T) {
	defaults := TriggerDefaults()
	for _, attribute := range TriggerAttributes {
		if _, known := defaults[attribute]; !known {
			t.Errorf("%s has no default", attribute)
		}
		if _, known := HeldTrigger(attribute, defaults[attribute], false); !known {
			t.Errorf("%s is not an attribute a write knows", attribute)
		}
	}
	if slices.Contains(TriggerAttributes, "size2") {
		t.Error("a trigger holds nothing under size2")
	}
}
