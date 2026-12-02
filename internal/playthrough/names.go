// Package playthrough reads the recordings the addon makes of a played
// mission and works out what happened in one. The addon sends engine values
// as text and decides nothing; what a recording means is decided here.
package playthrough

import "github.com/amterp/agentic-arma/internal/playthrough/format"

type (
	Line     = format.Line
	Event    = format.Event
	Kind     = format.Kind
	KindSpec = format.KindSpec
)

var (
	Kinds     = format.Kinds
	EchoMarks = format.EchoMarks
	// ChatChannelOf maps a say event's channel to a chat event's.
	ChatChannelOf = format.ChatChannelOf
)

const (
	FormatVersion        = format.FormatVersion
	MaxScriptErrors      = format.MaxScriptErrors
	MaxLineBytes         = format.MaxLineBytes
	MaxFileBytes         = format.MaxFileBytes
	MaxStoreBytes        = format.MaxStoreBytes
	MaxStoreFiles        = format.MaxStoreFiles
	MinFileAccountBytes  = format.MinFileAccountBytes
	FileSuffix           = format.FileSuffix
	FeedbackEchoMark     = format.FeedbackEchoMark
	SystemChannel        = format.SystemChannel
	RequestPrefix        = format.RequestPrefix
	PlayerPeriodS        = format.PlayerPeriodS
	FastPeriodS          = format.FastPeriodS
	SlowPeriodS          = format.SlowPeriodS
	KilledEndType        = format.KilledEndType
	CutFileLimit         = format.CutFileLimit
	EntityUnit           = format.EntityUnit
	EntityVehicle        = format.EntityVehicle
	EntityGroup          = format.EntityGroup
	EntityTrigger        = format.EntityTrigger
	KindOpen             = format.KindOpen
	KindEntity           = format.KindEntity
	KindPlayer           = format.KindPlayer
	KindUnits            = format.KindUnits
	KindSay              = format.KindSay
	KindMusic            = format.KindMusic
	KindPause            = format.KindPause
	KindMap              = format.KindMap
	KindShot             = format.KindShot
	KindImpact           = format.KindImpact
	KindHit              = format.KindHit
	KindSuppression      = format.KindSuppression
	KindCaptureLimit     = format.KindCaptureLimit
	KindGroupOrders      = format.KindGroupOrders
	KindMarkers          = format.KindMarkers
	KindSounds           = format.KindSounds
	KindVehicles         = format.KindVehicles
	KindGroups           = format.KindGroups
	KindTasks            = format.KindTasks
	KindTriggers         = format.KindTriggers
	KindKill             = format.KindKill
	KindGetIn            = format.KindGetIn
	KindGetOut           = format.KindGetOut
	KindEngine           = format.KindEngine
	KindWaypoint         = format.KindWaypoint
	KindCombatMode       = format.KindCombatMode
	KindTaskCurrent      = format.KindTaskCurrent
	KindChat             = format.KindChat
	KindFeedback         = format.KindFeedback
	KindScriptError      = format.KindScriptError
	KindScriptErrorLimit = format.KindScriptErrorLimit
	KindEnded            = format.KindEnded
	KindMissionEnd       = format.KindMissionEnd
	KindBridgeEnd        = format.KindBridgeEnd
	KindPlayerChanged    = format.KindPlayerChanged
	KindClose            = format.KindClose
)
