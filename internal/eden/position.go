package eden

import (
	"math"
	"strconv"
	"strings"

	"github.com/amterp/agentic-arma/internal/bridge/protocol"
)

// HeightStepM is how far a held height may differ from the one asked and
// still be the same position. The engine keeps heights as 32-bit floats and
// derives the height above terrain from heights above sea level, so a
// height comes back off by a rounding step of those: on Arma 3 2.22.154089,
// 4.8e-7 m at 5.6 m above sea level, 3.8e-6 m at 37 m and 1.5e-5 m at
// 257 m, the same for a unit, a vehicle and a static object, and never on
// the horizontal axes. This bound is the float step from 8192 m up to
// 16384 m, so it covers that rounding at any height a terrain has.
const HeightStepM = 1.0 / 1024

// SamePosition reports whether held is the position asked for: both are
// triples of finite numbers, equal east and north as the 32-bit floats the
// engine holds, and within HeightStepM in height.
func SamePosition(asked, held protocol.Value) bool {
	if asked.Kind != "a" || held.Kind != "a" || len(asked.Items) != 3 || len(held.Items) != 3 {
		return false
	}
	var askedM, heldM [3]float32
	for axis := range 3 {
		var askedOK, heldOK bool
		askedM[axis], askedOK = finite32(asked.Items[axis])
		heldM[axis], heldOK = finite32(held.Items[axis])
		if !askedOK || !heldOK {
			return false
		}
	}
	return askedM[0] == heldM[0] && askedM[1] == heldM[1] &&
		math.Abs(float64(askedM[2])-float64(heldM[2])) <= HeightStepM
}

func finite32(value protocol.Value) (float32, bool) {
	if value.Kind != "n" {
		return 0, false
	}
	number, err := strconv.ParseFloat(value.Text, 32)
	return float32(number), err == nil && !math.IsInf(number, 0) && !math.IsNaN(number)
}

// IsPosition reports whether an attribute name is an entity's position,
// which the engine takes in any letter case.
func IsPosition(attribute string) bool { return strings.EqualFold(attribute, "position") }
