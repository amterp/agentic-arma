package eden

import (
	"math"
	"strconv"
	"strings"

	"github.com/amterp/agentic-arma/internal/bridge/protocol"
)

// HeightStepM is how far a held height may differ from the one asked and
// still be the same position. The engine keeps a height above sea level as
// a 32-bit float and derives the height above terrain from it, so a height
// comes back off by one float step of the height above sea level: on Arma 3
// 2.22.154089, 4.8e-7 m at 5.6 m above sea level, 3.8e-6 m at 37 m and
// 1.5e-5 m at 257 m, the same for a unit, a vehicle and a static object,
// and never on the horizontal axes. This is the float step from 8192 m up
// to 16384 m, so it covers any height below that.
const HeightStepM = 1.0 / 1024

// SamePosition reports whether held is the position asked for: both are
// triples of numbers, equal east and north as the 32-bit floats the engine
// holds, and within HeightStepM in height.
func SamePosition(asked, held protocol.Value) bool {
	if asked.Kind != "a" || held.Kind != "a" || len(asked.Items) != 3 || len(held.Items) != 3 {
		return false
	}
	if !asked.Items[0].Equal(held.Items[0]) || !asked.Items[1].Equal(held.Items[1]) {
		return false
	}
	askedHeightM, held32, ok := heights(asked.Items[2], held.Items[2])
	return ok && math.Abs(float64(askedHeightM)-float64(held32)) <= HeightStepM
}

func heights(asked, held protocol.Value) (float32, float32, bool) {
	if asked.Kind != "n" || held.Kind != "n" {
		return 0, 0, false
	}
	a, errA := strconv.ParseFloat(asked.Text, 32)
	b, errB := strconv.ParseFloat(held.Text, 32)
	return float32(a), float32(b), errA == nil && errB == nil
}

// IsPosition reports whether an attribute name is an entity's position,
// which the engine takes in any letter case.
func IsPosition(attribute string) bool { return strings.EqualFold(attribute, "position") }
