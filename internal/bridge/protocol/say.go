package protocol

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"unicode/utf8"
)

// Say speaks one line in the running mission, as one of its units or as a
// side's headquarters. The request is data: the addon builds every engine
// call itself and takes no script.
var Say = operation[SayRequest, SayReply]("say", "say", "aarma_fnc_say", []Mode{Preview, SinglePlay})

// The channels a line can be spoken on.
const (
	SaySide    = "side"
	SayCommand = "command"
	SayGroup   = "group"
	SayVehicle = "vehicle"
	SayGlobal  = "global"
	SayDirect  = "direct"
	SaySystem  = "system"
)

var SayChannels = []string{SaySide, SayCommand, SayGroup, SayVehicle, SayGlobal, SayDirect, SaySystem}

// SaySides are the sides a headquarters can speak for, as the engine
// spells them.
var SaySides = []string{"WEST", "EAST", "GUER", "CIV"}

// SayDefaultIdentity is the headquarters identity used when none is named.
const SayDefaultIdentity = "HQ"

const (
	MaxSayTextChars = 1000
	MaxSayNameChars = 100
)

// The patterns are written without a backslash, so the addon can hold them
// in a string as they stand: SQF strings have no escapes. The engine
// matches a pattern against the whole string and ignores case, so each
// pattern spells both cases of every letter: Go's case folding would also
// let in letters outside ASCII, such as the Kelvin sign for K.
const (
	// SaySpeakerPattern admits a mission variable's name and an entity's
	// ID in a recording.
	SaySpeakerPattern  = `^[A-Za-z0-9_+/=-]{1,100}$`
	SayIdentityPattern = `^[A-Za-z0-9_]{1,100}$`
	// SaySoundPattern admits a file's name and nothing that could name a
	// folder, a drive or a parent: it has no separator and no colon.
	SaySoundPattern = `^[A-Za-z0-9_-][A-Za-z0-9_.-]{0,59}[.]([oO][gG][gG]|[wW][sS][sS]|[wW][aA][vV])$`
	// SaySoundDevicePattern matches a name Windows opens as a device and
	// not as a file, whatever follows its first dot. A sound's name must
	// not match it.
	SaySoundDevicePattern = `^([cC][oO][nN]|[pP][rR][nN]|[aA][uU][xX]|[nN][uU][lL]|[cC][oO][mM][0-9]|[lL][pP][tT][0-9])[.].*$`
)

var (
	saySpeaker     = regexp.MustCompile(SaySpeakerPattern)
	sayIdentity    = regexp.MustCompile(SayIdentityPattern)
	saySound       = regexp.MustCompile(SaySoundPattern)
	saySoundDevice = regexp.MustCompile(SaySoundDevicePattern)
)

// SayPlayer names the player as the speaker.
const SayPlayer = "player"

type SayRequest struct {
	Action
	// Speaker is a unit: the name of the mission variable that holds it,
	// its ID in the recording, or SayPlayer. Empty for a headquarters and
	// for the system channel.
	Speaker string `json:"speaker"`
	// HQSide and HQIdentity name a headquarters; HQIdentity is a class of
	// CfgHQIdentities.
	HQSide     string `json:"hq_side"`
	HQIdentity string `json:"hq_identity"`
	Channel    string `json:"channel"`
	Text       string `json:"text"`
	// Sound is the name of a sound file in the mission's folder, played
	// with the line. Empty for none.
	Sound string `json:"sound"`
}

// Why the addon said nothing, in SayReply.Problem.
const (
	SayNoUnit     = "no_unit"
	SayUnitDead   = "unit_dead"
	SayUnitOnFoot = "unit_on_foot"
	SayNoIdentity = "no_identity"
)

type SayReply struct {
	Result
	// Problem is empty when the line was spoken.
	Problem string `json:"problem"`
	// SoundDurationS is the length the engine reports for the sound. The
	// engine reports one second for a file it could not find.
	SoundDurationS float64 `json:"sound_duration_s"`
}

// Validate checks a request as the addon checks it.
func (r SayRequest) Validate() error {
	hq := r.HQSide != ""
	switch {
	case r.Text == "":
		return errors.New("the text is empty")
	case utf8.RuneCountInString(r.Text) > MaxSayTextChars:
		return fmt.Errorf("the text is longer than %d characters", MaxSayTextChars)
	case !slices.Contains(SayChannels, r.Channel):
		return fmt.Errorf("%q is not a channel", r.Channel)
	case r.Speaker != "" && !saySpeaker.MatchString(r.Speaker):
		return fmt.Errorf("%q is not a variable's name or an entity's ID in a recording", r.Speaker)
	case hq && !slices.Contains(SaySides, r.HQSide):
		return fmt.Errorf("%q is not a side", r.HQSide)
	case !hq && r.HQIdentity != "", hq && !sayIdentity.MatchString(r.HQIdentity):
		return fmt.Errorf("%q is not the name of a headquarters identity", r.HQIdentity)
	case r.Channel == SaySystem && (r.Speaker != "" || hq):
		return errors.New("the system channel has no speaker")
	case r.Channel != SaySystem && (r.Speaker == "") == !hq:
		return errors.New("a line has one speaker: a unit or a headquarters")
	case hq && r.Channel != SaySide && r.Channel != SayCommand:
		return fmt.Errorf("a headquarters speaks on the %s and %s channels only", SaySide, SayCommand)
	case r.Sound != "" && !saySound.MatchString(r.Sound):
		return fmt.Errorf("%q is not a sound file's name: letters, digits, '-', '_' and '.', ending in .ogg, .wss or .wav, with no folder", r.Sound)
	case saySoundDevice.MatchString(r.Sound):
		return fmt.Errorf("%q begins with a name Windows keeps for a device, such as CON or COM1, so it would not open as a file", r.Sound)
	}
	return nil
}
