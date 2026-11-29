package eden

// The unit attributes that say who plays. Exactly one unit holds Player:
// writing it on a second unit clears it on the first. In a single-player
// mission a Playable unit is one the player can switch to.
const (
	Player   = "ControlSP"
	Playable = "ControlMP"
)
