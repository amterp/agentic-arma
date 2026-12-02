// Package format defines a playthrough recording: one JSON Lines file per
// played mission, each line framed by the extension around an event the
// addon's recorder wrote. The extension's writer and the CLI's reader both
// build on it, so it imports nothing that touches the disk.
package format

import (
	"encoding/json"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"time"
)

const (
	FormatVersion = 1

	MaxLineBytes  = 64 << 10
	MaxFileBytes  = 64 << 20
	MaxStoreBytes = 2 << 30
	MaxStoreFiles = 4096
	// A file counts as at least this much toward MaxStoreBytes, so a loop
	// that opens recordings cannot fill a directory with empty files.
	MinFileAccountBytes = 64 << 10

	FileSuffix = ".jsonl"

	MaxRowsPerLine  = 100
	MaxUnits        = 500
	MaxVehicles     = 200
	MaxGroups       = 200
	MaxTasks        = 100
	MaxTriggers     = 200
	MaxMods         = 64
	MaxTextChars    = 1000
	MaxNameChars    = 200
	MaxScriptErrors = 200
	MaxHeldEvents   = 200
	CutMarker       = "...[cut]"

	// How often the addon samples, in seconds of the mission clock. A kind
	// written only when changed can have changed no earlier than one period
	// before the line that shows the change.
	PlayerPeriodS = 1
	FastPeriodS   = 2 // vehicles, tasks, triggers
	SlowPeriodS   = 5 // units, groups

	// The engine's end type after the player's death, which is not an ending.
	KilledEndType = "KILLED"

	// What the addon shows the player after a message is taken. The reader
	// knows the line by these words and leaves it out of the timeline.
	// FeedbackEchoMark is the one recordings made before notes and requests
	// hold.
	FeedbackEchoMark     = "feedback noted: "
	EchoNote             = "aarma note: "
	EchoRequestSent      = "aarma request sent: "
	EchoRequestUnwatched = "aarma request recorded, no agent is watching: "

	// SystemChannel is the chat channel of systemChat, where the echo is
	// written.
	SystemChannel = "16"

	// RequestPrefix begins a message the player wants acted on now.
	RequestPrefix = "!"
)

// ChatChannelOf maps a say event's channel to the number the engine's chat
// handler reports for the same line. A channel that is not here never
// reaches that handler.
var ChatChannelOf = map[string]string{"global": "0", "side": "1", "command": "2", "group": "3", "vehicle": "4", "system": SystemChannel}

// EchoMarks are every form of the line shown back to the player.
var EchoMarks = []string{FeedbackEchoMark, EchoNote, EchoRequestSent, EchoRequestUnwatched}

// Line is one line of a recording as the extension frames it. The extension
// sets every field but E, which is the addon's text, checked only for being
// valid JSON.
type Line struct {
	N          int64  `json:"n"`
	WallUnixMs int64  `json:"wall_unix_ms"`
	Format     int    `json:"format,omitempty"`
	PID        int    `json:"pid,omitempty"`
	Extension  string `json:"extension,omitempty"`
	Generation string `json:"generation,omitempty"`
	Dropped    int64  `json:"dropped,omitempty"`
	Cut        string `json:"cut,omitempty"`
}

const CutFileLimit = "file_limit"

// Kind names what an event line records.
type Kind string

const (
	KindOpen        Kind = "open"
	KindEntity      Kind = "entity"
	KindPlayer      Kind = "player"
	KindUnits       Kind = "units"
	KindVehicles    Kind = "vehicles"
	KindGroups      Kind = "groups"
	KindTasks       Kind = "tasks"
	KindTriggers    Kind = "triggers"
	KindKill        Kind = "kill"
	KindGetIn       Kind = "get_in"
	KindGetOut      Kind = "get_out"
	KindEngine      Kind = "engine"
	KindWaypoint    Kind = "waypoint"
	KindCombatMode  Kind = "combat_mode"
	KindTaskCurrent Kind = "task_current"
	KindChat        Kind = "chat"
	KindFeedback    Kind = "feedback"
	// KindSay is a line the bridge spoke in the mission for an agent,
	// written before the engine is asked to show it.
	KindSay              Kind = "say"
	KindMusic            Kind = "music"
	KindPause            Kind = "pause"
	KindMap              Kind = "map"
	KindShot             Kind = "shot"
	KindImpact           Kind = "impact"
	KindHit              Kind = "hit"
	KindSuppression      Kind = "suppression"
	KindCaptureLimit     Kind = "capture_limit"
	KindGroupOrders      Kind = "group_orders"
	KindMarkers          Kind = "markers"
	KindSounds           Kind = "sounds"
	KindScriptError      Kind = "script_error"
	KindScriptErrorLimit Kind = "script_error_limit"
	KindEnded            Kind = "ended"
	KindMissionEnd       Kind = "mission_end"
	// KindBridgeEnd is written when the bridge is asked to end the mission,
	// as `aarma test` and `aarma preview end` do. The engine then raises the
	// same Ended event a completed mission raises, with the name END1.
	KindBridgeEnd     Kind = "bridge_end"
	KindPlayerChanged Kind = "player_changed"
	KindClose         Kind = "close"
)

// Event is the addon's part of a line. Every value is text: the engine's
// JSON encoder rounds numbers to six significant digits, so the addon
// formats each number itself. Which fields a kind carries is in Kinds.
type Event struct {
	K    Kind   `json:"k"`
	SimS string `json:"sim_s,omitempty"`

	MissionName      string     `json:"mission_name,omitempty"`
	MissionSource    string     `json:"mission_source,omitempty"`
	BriefingName     string     `json:"briefing_name,omitempty"`
	World            string     `json:"world,omitempty"`
	MissionDir       string     `json:"mission_dir,omitempty"`
	InPreview        string     `json:"in_preview,omitempty"`
	PreviewSerial    string     `json:"preview_serial,omitempty"`
	PreviewRequestID string     `json:"preview_request_id,omitempty"`
	EditorUnsaved    string     `json:"editor_unsaved,omitempty"`
	ReportMarker     string     `json:"report_marker,omitempty"`
	GameVersion      string     `json:"game_version,omitempty"`
	GameBuild        string     `json:"game_build,omitempty"`
	Mods             [][]string `json:"mods,omitempty"`
	MissionDate      string     `json:"mission_date,omitempty"`
	UTC              string     `json:"utc,omitempty"`

	ID         string `json:"id,omitempty"`
	EntityKind string `json:"entity_kind,omitempty"`
	Class      string `json:"class,omitempty"`
	VarName    string `json:"var_name,omitempty"`
	Name       string `json:"name,omitempty"`
	Side       string `json:"side,omitempty"`
	GroupID    string `json:"group_id,omitempty"`

	// Watched is whether the addon believed an agent was watching when the
	// player's message was taken. Recordings made before it existed omit it.
	Watched string `json:"watched,omitempty"`

	ScreenshotSeq ScreenshotSequence `json:"screenshot_seq,omitempty"`

	PlayerID      string       `json:"player_id,omitempty"`
	PosASL        []string     `json:"pos_asl,omitempty"`
	Dir           string       `json:"dir,omitempty"`
	VehicleID     string       `json:"vehicle_id,omitempty"`
	Damage        string       `json:"damage,omitempty"`
	AccTime       string       `json:"acc_time,omitempty"`
	FPS           string       `json:"fps,omitempty"`
	CameraMode    OptionalText `json:"camera_mode,omitempty"`
	CameraPosASLM OptionalText `json:"camera_pos_asl_m,omitempty"`
	ViewDirection OptionalText `json:"view_direction,omitempty"`
	AimDirection  OptionalText `json:"aim_direction,omitempty"`
	CursorID      OptionalText `json:"cursor_id,omitempty"`
	VehicleDamage OptionalText `json:"vehicle_damage,omitempty"`

	Rows    [][]string `json:"rows,omitempty"`
	RowsCut string     `json:"rows_cut,omitempty"`

	KilledID      string `json:"killed_id,omitempty"`
	KillerID      string `json:"killer_id,omitempty"`
	InstigatorID  string `json:"instigator_id,omitempty"`
	UnitID        string `json:"unit_id,omitempty"`
	Role          string `json:"role,omitempty"`
	On            string `json:"on,omitempty"`
	WaypointIndex string `json:"waypoint_index,omitempty"`
	Mode          string `json:"mode,omitempty"`
	TaskID        string `json:"task_id,omitempty"`
	Channel       string `json:"channel,omitempty"`
	From          string `json:"from,omitempty"`
	Typed         string `json:"typed,omitempty"`
	// Identity is the headquarters identity a say event spoke as, with
	// Side; Sound the sound file played with it.
	Identity   string `json:"identity,omitempty"`
	Sound      string `json:"sound,omitempty"`
	TrackClass string `json:"track_class,omitempty"`
	Action     string `json:"action,omitempty"`
	Text       string `json:"text,omitempty"`
	Message    string `json:"message,omitempty"`
	File       string `json:"file,omitempty"`
	Line       string `json:"line,omitempty"`
	Ending     string `json:"ending,omitempty"`
	Failed     string `json:"failed,omitempty"`
}

type ScreenshotSequence = OptionalText

type OptionalText string

func (s *OptionalText) UnmarshalJSON(data []byte) error {
	var value string
	// Older readers ignored these fields even when their values were not text.
	_ = json.Unmarshal(data, &value)
	*s = OptionalText(value)
	return nil
}

// KindSpec says what a kind of event must carry. Columns names the cells of
// each row for a kind that has rows, in the order the addon writes them.
type KindSpec struct {
	Required []string
	Columns  []string
}

// Kinds is the one definition of the recording's events. The addon's field
// names are generated from it, and the reader checks every line against it.
var Kinds = map[Kind]KindSpec{
	KindOpen:   {Required: []string{"mission_name", "world", "in_preview", "player_id", "utc"}},
	KindEntity: {Required: []string{"id", "entity_kind"}},
	KindPlayer: {Required: []string{"sim_s", "pos_asl", "dir", "damage"}},
	KindUnits: {Required: []string{"sim_s"},
		Columns: []string{"id", "x", "y", "z", "dir", "vehicle_id", "alive", "damage"}},
	KindVehicles: {Required: []string{"sim_s"},
		Columns: []string{"id", "x", "y", "z", "height_atl", "on_ground", "engine_on", "speed_kmh", "crew_count", "damage"}},
	KindGroups: {Required: []string{"sim_s"},
		Columns: []string{"id", "leader_id", "behaviour", "combat_mode", "current_waypoint", "unit_count"}},
	KindTasks: {Required: []string{"sim_s"},
		Columns: []string{"task_id", "title", "state", "destination"}},
	KindTriggers: {Required: []string{"sim_s"},
		Columns: []string{"id", "activated"}},
	KindKill:        {Required: []string{"sim_s", "killed_id"}},
	KindGetIn:       {Required: []string{"sim_s", "vehicle_id", "unit_id"}},
	KindGetOut:      {Required: []string{"sim_s", "vehicle_id", "unit_id"}},
	KindEngine:      {Required: []string{"sim_s", "vehicle_id", "on"}},
	KindWaypoint:    {Required: []string{"sim_s", "group_id", "waypoint_index"}},
	KindCombatMode:  {Required: []string{"sim_s", "group_id", "mode"}},
	KindTaskCurrent: {Required: []string{"sim_s", "task_id"}},
	// A radio message the game speaks without writing it has no text.
	KindChat:     {Required: []string{"sim_s"}},
	KindFeedback: {Required: []string{"sim_s", "text"}},
	KindSay:      {Required: []string{"sim_s", "channel", "text"}},
	KindMusic:    {Required: []string{"sim_s", "track_class", "action"}},
	KindPause:    {Required: []string{"sim_s", "action"}},
	KindMap:      {Required: []string{"sim_s", "action"}},
	KindShot: {
		Required: []string{"sim_s", "rows"},
		Columns:  []string{"observed_sim_s", "shot_id", "source_id", "instigator_id", "ammo_class", "east_asl_m", "north_asl_m", "alt_asl_m"},
	},
	KindImpact: {
		Required: []string{"sim_s", "rows"},
		Columns:  []string{"observed_sim_s", "shot_id", "target_id", "source_id", "instigator_id", "ammo_class", "east_asl_m", "north_asl_m", "alt_asl_m", "mode"},
	},
	KindHit: {
		Required: []string{"sim_s", "rows"},
		Columns:  []string{"observed_sim_s", "target_id", "source_id", "instigator_id", "damage", "source_east_asl_m", "source_north_asl_m", "source_alt_asl_m"},
	},
	KindSuppression: {
		Required: []string{"sim_s", "rows"},
		Columns:  []string{"observed_sim_s", "shot_id", "target_id", "source_id", "instigator_id", "ammo_class", "distance_m", "source_east_asl_m", "source_north_asl_m", "source_alt_asl_m"},
	},
	KindCaptureLimit: {
		Required: []string{"sim_s", "rows"},
		Columns:  []string{"kind", "omitted"},
	},
	KindGroupOrders: {
		Required: []string{"sim_s", "rows"},
		Columns: []string{"id", "leader_id", "east_asl_m", "north_asl_m", "alt_asl_m", "command", "waypoint_type",
			"waypoint_east_asl_m", "waypoint_north_asl_m", "waypoint_alt_asl_m"},
	},
	KindMarkers: {
		Required: []string{"sim_s", "rows"},
		Columns:  []string{"id", "text", "shape", "marker_type", "color", "alpha", "east_m", "north_m"},
	},
	KindSounds: {
		Required: []string{"sim_s", "rows"},
		Columns:  []string{"id", "sound"},
	},
	KindScriptError:      {Required: []string{"sim_s", "message"}},
	KindScriptErrorLimit: {Required: []string{"sim_s"}},
	KindEnded:            {Required: []string{"sim_s"}},
	KindMissionEnd:       {Required: []string{"sim_s"}},
	KindBridgeEnd:        {Required: []string{"sim_s"}},
	KindPlayerChanged:    {Required: []string{"sim_s", "player_id"}},
	KindClose:            {Required: []string{"sim_s"}},
}

// Entity kinds the addon writes in an entity line.
const (
	EntityUnit    = "unit"
	EntityVehicle = "vehicle"
	EntityGroup   = "group"
	EntityTrigger = "trigger"
)

// FieldNames lists every JSON field an event can carry, sorted.
func FieldNames() []string {
	t := reflect.TypeFor[Event]()
	names := make([]string, 0, t.NumField())
	for i := range t.NumField() {
		name, _, _ := strings.Cut(t.Field(i).Tag.Get("json"), ",")
		names = append(names, name)
	}
	slices.Sort(names)
	return names
}

// KindNames lists the kinds, sorted.
func KindNames() []Kind {
	names := make([]Kind, 0, len(Kinds))
	for kind := range Kinds {
		names = append(names, kind)
	}
	slices.Sort(names)
	return names
}

// Has reports whether the event carries a value for a JSON field.
func (e Event) Has(name string) bool {
	v := reflect.ValueOf(e)
	t := v.Type()
	for i := range t.NumField() {
		tag, _, _ := strings.Cut(t.Field(i).Tag.Get("json"), ",")
		if tag == name {
			return !v.Field(i).IsZero()
		}
	}
	return false
}

const idTimeLayout = "20060102T150405Z"

var idPattern = regexp.MustCompile(`^[0-9]{8}T[0-9]{6}Z-[a-z2-7]{8}$`)

// NewID names a recording from the moment it starts and eight random
// characters. The name sorts by time.
func NewID(start time.Time, random string) string {
	return start.UTC().Format(idTimeLayout) + "-" + random
}

// ParseID returns the start time an ID names, and whether it is an ID.
func ParseID(id string) (time.Time, bool) {
	if !idPattern.MatchString(id) {
		return time.Time{}, false
	}
	start, err := time.Parse(idTimeLayout, id[:len(idTimeLayout)])
	return start, err == nil
}

// StoreDir is where recordings live below the user's Local AppData.
func StoreDir(localAppData string) string {
	return filepath.Join(localAppData, "aarma", "playthroughs")
}
