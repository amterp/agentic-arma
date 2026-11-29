package eden

import (
	"strconv"
	"testing"

	"github.com/amterp/agentic-arma/internal/bridge/protocol"
)

func position(eastM, northM, heightM float64) protocol.Value {
	number := func(value float64) protocol.Value {
		held, _ := protocol.Received([]byte(strconv.FormatFloat(value, 'f', -1, 64)))
		return held
	}
	return protocol.Value{Kind: "a", Items: []protocol.Value{number(eastM), number(northM), number(heightM)}}
}

func TestSamePositionAllowsAFloatStepOfHeightAndNothingElse(t *testing.T) {
	asked := position(4310, 3900, 25)
	for name, c := range map[string]struct {
		held protocol.Value
		want bool
	}{
		"the same":                        {position(4310, 3900, 25), true},
		"a float step lower, as measured": {position(4310, 3900, 24.999985), true},
		"a float step higher":             {position(4310, 3900, 25.00003), true},
		"just inside the step":            {position(4310, 3900, 25.0009), true},
		"a millimeter and a half":         {position(4310, 3900, 25.0015), false},
		"dropped to the ground":           {position(4310, 3900, 0), false},
		"a centimeter east":               {position(4310.01, 3900, 25), false},
		"the smallest step north":         {position(4310, 3900.0005, 25), false},
		"two numbers":                     {protocol.Value{Kind: "a", Items: position(4310, 3900, 25).Items[:2]}, false},
		"text where the height should be": {protocol.Value{Kind: "a", Items: append(position(4310, 3900, 25).Items[:2:2], protocol.Value{Kind: "s", Text: "25"})}, false},
		"text east on both sides":         {protocol.Value{Kind: "a", Items: append([]protocol.Value{{Kind: "s", Text: "east"}}, position(4310, 3900, 25).Items[1:]...)}, false},
		"not an array":                    {protocol.Value{Kind: "s", Text: "[4310,3900,25]"}, false},
	} {
		if got := SamePosition(asked, c.held); got != c.want {
			t.Errorf("%s: SamePosition = %v, want %v", name, got, c.want)
		}
	}
}

func TestIsPositionTakesAnyLetterCase(t *testing.T) {
	for attribute, want := range map[string]bool{"position": true, "Position": true, "POSITION": true, "positions": false, "rotation": false, "": false} {
		if IsPosition(attribute) != want {
			t.Errorf("IsPosition(%q) = %v, want %v", attribute, !want, want)
		}
	}
}
