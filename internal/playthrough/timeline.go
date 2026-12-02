package playthrough

import (
	"fmt"
	"math"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Entity is an object, group or trigger the recording describes once.
type Entity struct {
	ID      string
	Kind    string
	Class   string
	VarName string
	Name    string
	Side    string
	GroupID string
}

// UnknownKind is the kind of every timeline event whose recorded kind this
// reader does not know. The recorded name is text the game chose, so it never
// becomes a kind, a count's name or a filter.
const UnknownKind = "unknown"

// TimelineEvent is one thing that happened, recorded by a handler in the game
// or derived here from two samples. A derived event says so and names the two
// mission times it lies between; AtSimS is then the later one.
// ChatNoText is the timeline kind of a chat event with no text: a radio
// message the game speaks without writing it. A fight produces many times
// more of them than of everything else, so readers leave them out unless
// asked.
const ChatNoText = "chat_no_text"

type TimelineEvent struct {
	// Index is the event's place in a finished recording's timeline. An
	// event of a followed recording has none.
	Index        int         `json:"index,omitempty"`
	AtSimS       float64     `json:"at_sim_s"`
	ElapsedWallS *float64    `json:"elapsed_wall_s,omitempty"`
	BetweenSimS  *[2]float64 `json:"between_sim_s,omitempty"`
	Kind         string      `json:"kind"`
	Derived      bool        `json:"derived,omitempty"`
	// UnknownKind is the kind's name as the recording wrote it, when this
	// reader does not know it and Kind is UnknownKind.
	UnknownKind string `json:"unknown_kind,omitempty"`

	Unit       string `json:"unit,omitempty"`
	Vehicle    string `json:"vehicle,omitempty"`
	Group      string `json:"group,omitempty"`
	Trigger    string `json:"trigger,omitempty"`
	Task       string `json:"task,omitempty"`
	Killer     string `json:"killer,omitempty"`
	Instigator string `json:"instigator,omitempty"`

	Role          string `json:"role,omitempty"`
	State         string `json:"state,omitempty"`
	Mode          string `json:"mode,omitempty"`
	Behaviour     string `json:"behaviour,omitempty"`
	WaypointIndex *int   `json:"waypoint_index,omitempty"`
	On            *bool  `json:"on,omitempty"`
	Text          string `json:"text,omitempty"`
	// Label says how the player meant a message: LabelRequest or LabelNote.
	Label string `json:"label,omitempty"`
	// Watched is whether the game believed an agent was watching when the
	// message was taken. Nil for a recording that does not say.
	Watched *bool  `json:"watched,omitempty"`
	From    string `json:"from,omitempty"`
	Channel string `json:"channel,omitempty"`
	// Sound is the sound file a say event played with its line.
	Sound      string   `json:"sound,omitempty"`
	TrackClass string   `json:"track_class,omitempty"`
	Action     string   `json:"action,omitempty"`
	Message    string   `json:"message,omitempty"`
	File       string   `json:"file,omitempty"`
	Line       string   `json:"line,omitempty"`
	Ending     string   `json:"ending,omitempty"`
	Failed     *bool    `json:"failed,omitempty"`
	DamageFrom *float64 `json:"damage_from,omitempty"`
	DamageTo   *float64 `json:"damage_to,omitempty"`

	// PosASLM is where a still group's leader stands.
	PosASLM *[3]float64 `json:"pos_asl_m,omitempty"`

	CrewCount       *int     `json:"crew_count,omitempty"`
	PlayerAboard    *bool    `json:"player_aboard,omitempty"`
	PlayerDistanceM *float64 `json:"player_distance_m,omitempty"`

	Screenshot    *FeedbackScreenshot `json:"screenshot,omitempty"`
	ScreenshotSeq uint32              `json:"-"`

	Rows    []map[string]string `json:"rows,omitempty"`
	RowsCut bool                `json:"rows_cut,omitempty"`
	Combat  *CombatObservation  `json:"combat,omitempty"`
	Omitted int                 `json:"omitted,omitempty"`
	Order   *GroupOrder         `json:"order,omitempty"`
	Marker  *Marker             `json:"marker,omitempty"`

	WallUnixMs int64 `json:"-"`
	// FileLine is the recording line that produced the event.
	FileLine int `json:"-"`
	// entityIDs are the entities the event is about, for filtering.
	entityIDs []string
	// side is the side of an event that names one without an entity, as a
	// line spoken by a headquarters does.
	side   string
	sample *recordedSample
}

type FeedbackScreenshot struct {
	File string `json:"file"`
	Path string `json:"path,omitempty"`
}

// PlayerSample is the player's state at one mission second.
type PlayerSample struct {
	SimS       float64
	WallUnixMs int64
	PosASL     [3]float64
	VehicleID  string
	Damage     float64
	FPS        float64
}

// Ending says how the mission ended, by the rules the scenario tests use: the
// engine's Ended event is a completed mission, a win; its missionEnd account
// with the failed flag is a loss; the player's death alone is not an ending.
type Ending struct {
	State        string      `json:"state"` // win, loss or none
	Name         string      `json:"name,omitempty"`
	AtSimS       *float64    `json:"at_sim_s,omitempty"`
	BetweenSimS  *[2]float64 `json:"between_sim_s,omitempty"`
	PlayerKilled bool        `json:"player_killed,omitempty"`
	Detail       string      `json:"detail,omitempty"`
}

// Timeline is a recording worked out: who was there and what happened.
type Timeline struct {
	Entities    map[string]Entity
	Events      []TimelineEvent
	Player      []PlayerSample
	Ending      Ending
	FirstWallMs int64
	LastWallMs  int64
	LastSimS    float64
	Closed      bool
	// ScriptErrorsCut is set when the addon stopped recording script errors
	// at its limit, so the count is a lower bound.
	ScriptErrorsCut bool
}

type vehicleState struct {
	damageSample
	onGround bool
}

type unitState struct {
	damageSample
	vehicleID string
}

type lastLine struct {
	simS   float64
	values map[string]string
	seen   bool
	// inSnapshot holds the keys of the snapshot being read. A key that
	// comes twice in one snapshot is two things the recording could not
	// tell apart, and comparing them with each other would report a
	// change at every snapshot, so only the first is followed.
	inSnapshot map[string]bool
}

type builder struct {
	t            *Timeline
	playerID     string
	playerDamage damageSample
	vehicles     map[string]vehicleState
	units        map[string]unitState
	behaviour    lastLine
	tasks        lastLine
	taskTitle    map[string]string
	triggers     lastLine
	shots        map[string]combatShot
	impacts      map[impactTarget]bool
	observations map[Kind]*observedRows
	// boarded holds the last mission time a handler recorded a unit getting
	// in or out, so the same change is not derived again from samples.
	boarded    map[string]float64
	missionEnd float64
	hasEnded   bool
	// taskCurrentAt is where the last task_current event sits in Events.
	taskCurrentAt *int
	// said holds the lines the bridge spoke whose own chat line has not
	// come yet.
	said []saidLine
	// whole is set when the recording is read as a finished whole, where an
	// earlier event may still be changed. A followed recording has already
	// printed it.
	whole bool
	// fileLine is the line being added.
	fileLine int
	// bridgeEndS is the mission time the bridge was asked to end the mission.
	bridgeEndS  *float64
	lossBetween *[2]float64
}

func newBuilder(header Line, open Event) *builder {
	return &builder{
		t:            &Timeline{Entities: map[string]Entity{}, Ending: Ending{State: "none"}, FirstWallMs: header.WallUnixMs, LastWallMs: header.WallUnixMs},
		playerID:     open.PlayerID,
		vehicles:     map[string]vehicleState{},
		units:        map[string]unitState{},
		taskTitle:    map[string]string{},
		boarded:      map[string]float64{},
		shots:        map[string]combatShot{},
		impacts:      map[impactTarget]bool{},
		observations: map[Kind]*observedRows{},
	}
}

func (b *builder) entity(record Record) {
	if event := record.Event; event.K == KindEntity && !record.UnknownKind {
		b.t.Entities[event.ID] = Entity{ID: event.ID, Kind: event.EntityKind, Class: event.Class, VarName: event.VarName,
			Name: firstNonEmpty(event.Name, event.Text), Side: event.Side, GroupID: event.GroupID}
	}
}

// Build works a finished recording out into a timeline.
func Build(rec *Recording) *Timeline {
	return build(rec, false)
}

// BuildWithSamples includes sample entries in the timeline's order and index.
// Decode their rows only when printing a page.
func BuildWithSamples(rec *Recording) *Timeline {
	return build(rec, true)
}

func build(rec *Recording, includeSamples bool) *Timeline {
	b := newBuilder(rec.Header, rec.Open)
	b.whole = true
	// An event can name an entity whose own line comes later, when the addon
	// held the event until the recording opened.
	for _, record := range rec.Records {
		b.entity(record)
	}
	for i := range rec.Records {
		record := &rec.Records[i]
		b.add(*record)
		if includeSamples {
			if sample, ok := sampleEvent(record, b.playerID); ok {
				b.t.Events = append(b.t.Events, sample)
			}
		}
	}
	sort.SliceStable(b.t.Events, func(i, j int) bool { return b.t.Events[i].AtSimS < b.t.Events[j].AtSimS })
	for i := range b.t.Events {
		b.t.Events[i].Index = i + 1
	}
	b.finishEnding()
	return b.t
}

// Follower works a recording out line by line while it is still being
// written. It gives the events Build gives, with three differences a reader
// of a live recording has to accept: events come in the order their lines
// were written, so a message's mission time, taken when the player opened
// the box, can be earlier than the event before it; an event about an entity
// whose own line comes later names it by ID alone; and several changes of
// the current task at one mission time all appear, where Build keeps the
// last.
type Follower struct{ b *builder }

func NewFollower(header Line, open Event) *Follower {
	return &Follower{b: newBuilder(header, open)}
}

// Add takes the next record and returns the events it produced.
func (f *Follower) Add(record Record) []TimelineEvent {
	before := len(f.b.t.Events)
	f.b.entity(record)
	f.b.add(record)
	return f.b.t.Events[before:len(f.b.t.Events):len(f.b.t.Events)]
}

// Timeline is the recording as far as it has been followed. Its ending is
// the one a recording that stopped here would have.
func (f *Follower) Timeline() *Timeline {
	f.b.finishEnding()
	return f.b.t
}

func (b *builder) add(record Record) {
	event := record.Event
	b.fileLine = record.FileLine
	simS, _ := number(event.SimS)
	if record.WallUnixMs > b.t.LastWallMs {
		b.t.LastWallMs = record.WallUnixMs
	}
	if simS > b.t.LastSimS {
		b.t.LastSimS = simS
	}
	out := TimelineEvent{AtSimS: simS, Kind: string(event.K), WallUnixMs: record.WallUnixMs}
	if record.UnknownKind {
		out.Kind, out.UnknownKind = UnknownKind, string(event.K)
		b.emit(out)
		return
	}
	switch event.K {
	case KindPlayer:
		b.player(event, simS, record.WallUnixMs)
	case KindUnits:
		b.unitRows(event, simS)
	case KindVehicles:
		b.vehicleRows(event, simS)
	case KindGroups:
		b.changes(&b.behaviour, event, simS, SlowPeriodS, 0, 2, func(id, was, now string, between [2]float64) {
			if was == "" {
				return
			}
			b.emit(TimelineEvent{AtSimS: simS, BetweenSimS: &between, Kind: "behaviour", Derived: true,
				Group: b.label(id), Behaviour: now, entityIDs: []string{id}})
		})
	case KindTasks:
		for _, row := range event.Rows {
			b.taskTitle[row[0]] = firstNonEmpty(row[1], row[0])
		}
		b.changes(&b.tasks, event, simS, FastPeriodS, 0, 2, func(id, was, now string, between [2]float64) {
			b.emit(TimelineEvent{AtSimS: simS, BetweenSimS: &between, Kind: "task_state", Derived: true,
				Task: b.taskTitle[id], State: now})
		})
	case KindTriggers:
		b.changes(&b.triggers, event, simS, FastPeriodS, 0, 1, func(id, was, now string, between [2]float64) {
			kind := "trigger_deactivated"
			if now == "true" {
				kind = "trigger_activated"
			} else if was == "" {
				return
			}
			b.emit(TimelineEvent{AtSimS: simS, BetweenSimS: &between, Kind: kind, Derived: true,
				Trigger: b.label(id), entityIDs: []string{id}})
		})
	case KindKill:
		out.Unit, out.Killer, out.Instigator = b.label(event.KilledID), b.label(event.KillerID), b.label(event.InstigatorID)
		out.entityIDs = []string{event.KilledID, event.KillerID, event.InstigatorID}
		b.emit(out)
	case KindGetIn, KindGetOut:
		out.Unit, out.Vehicle, out.Role = b.label(event.UnitID), b.label(event.VehicleID), event.Role
		out.entityIDs = []string{event.UnitID, event.VehicleID}
		b.boarded[event.UnitID] = simS
		b.emit(out)
	case KindEngine:
		on := event.On == "true"
		out.Vehicle, out.On, out.entityIDs = b.label(event.VehicleID), &on, []string{event.VehicleID}
		b.emit(out)
	case KindWaypoint:
		out.Group, out.entityIDs = b.label(event.GroupID), []string{event.GroupID}
		if index, err := strconv.Atoi(event.WaypointIndex); err == nil {
			out.WaypointIndex = &index
		}
		b.emit(out)
	case KindCombatMode:
		out.Group, out.Mode, out.entityIDs = b.label(event.GroupID), event.Mode, []string{event.GroupID}
		b.emit(out)
	case KindTaskCurrent:
		out.Task = firstNonEmpty(b.taskTitle[event.TaskID], event.TaskID)
		// A script that ends several tasks at once makes the engine change
		// the current task once for each, all at one mission time. Only
		// the last is what the player was left with.
		if b.whole && b.taskCurrentAt != nil && b.t.Events[*b.taskCurrentAt].AtSimS == simS {
			b.t.Events[*b.taskCurrentAt].Task = out.Task
			return
		}
		at := len(b.t.Events)
		b.taskCurrentAt = &at
		b.emit(out)
	case KindChat:
		// The addon echoes an accepted message into the system chat so the
		// player sees it was taken. The feedback event already holds it.
		if event.Channel == SystemChannel && isEcho(event.Text) {
			return
		}
		if b.spokenByBridge(event, simS) {
			return
		}
		out.Text, out.From, out.Channel = event.Text, event.From, event.Channel
		out.entityIDs = []string{event.UnitID}
		if event.Text == "" {
			out.Kind = ChatNoText
		}
		b.emit(out)
	case KindSay:
		out.Channel, out.Text, out.Sound = event.Channel, event.Text, event.Sound
		if event.UnitID != "" {
			out.Unit, out.entityIDs = b.label(event.UnitID), []string{event.UnitID}
		}
		if event.Side != "" {
			out.From, out.side = strings.TrimSpace(event.Side+" "+event.Identity), event.Side
		}
		// A headquarters' line never reaches the chat handler.
		if channel, heard := ChatChannelOf[event.Channel]; heard && event.Side == "" {
			b.said = append(b.said, saidLine{channel: channel, unitID: event.UnitID, text: event.Text, simS: simS})
		}
		b.emit(out)
	case KindMusic:
		out.TrackClass, out.Action = event.TrackClass, event.Action
		b.emit(out)
	case KindPause, KindMap:
		out.Action, out.Mode = event.Action, event.Mode
		if record.WallUnixMs >= b.t.FirstWallMs {
			elapsedWallS := (float64(record.WallUnixMs) - float64(b.t.FirstWallMs)) / 1000
			out.ElapsedWallS = &elapsedWallS
		}
		b.emit(out)
	case KindShot, KindImpact, KindHit, KindSuppression:
		b.combat(record, out)
	case KindCaptureLimit:
		b.captureLimit(event, out)
	case KindGroupOrders, KindMarkers, KindSounds:
		b.observeRows(event, out)
	case KindFeedback:
		out.Text, out.Label = event.Text, MessageLabel(event.Text)
		if event.Watched != "" {
			watched := event.Watched == "true"
			out.Watched = &watched
		}
		screenshotSeq := string(event.ScreenshotSeq)
		if seq, err := strconv.ParseUint(screenshotSeq, 10, 24); err == nil && strconv.FormatUint(seq, 10) == screenshotSeq {
			out.ScreenshotSeq = uint32(seq)
		}
		b.emit(out)
	case KindScriptError:
		out.Message, out.File, out.Line = event.Message, event.File, event.Line
		b.emit(out)
	case KindScriptErrorLimit:
		b.t.ScriptErrorsCut = true
		b.emit(out)
	case KindBridgeEnd:
		if b.bridgeEndS == nil {
			b.bridgeEndS = &simS
		}
		b.emit(out)
	case KindEnded:
		// The Ended event the bridge's own ending raises says nothing about
		// how the mission went.
		if b.bridgeEndS != nil {
			return
		}
		out.Ending = event.Ending
		if !b.hasEnded {
			b.hasEnded = true
			at := simS
			b.t.Ending = Ending{State: "win", Name: event.Ending, AtSimS: &at, PlayerKilled: b.t.Ending.PlayerKilled}
		}
		b.emit(out)
	case KindMissionEnd:
		failed := event.Failed == "true"
		out.Ending, out.Failed = event.Ending, &failed
		between := [2]float64{math.Max(b.missionEnd, millis(simS-PlayerPeriodS)), simS}
		b.missionEnd = simS
		switch {
		case failed && !b.hasEnded && b.t.Ending.State != "loss":
			at := simS
			b.t.Ending = Ending{State: "loss", Name: event.Ending, AtSimS: &at, BetweenSimS: &between, PlayerKilled: b.t.Ending.PlayerKilled}
		case event.Ending == KilledEndType:
			b.t.Ending.PlayerKilled = true
		}
		b.emit(out)
	case KindPlayerChanged:
		if b.playerID != event.PlayerID {
			b.playerDamage = damageSample{}
		}
		b.playerID = event.PlayerID
		out.Unit, out.entityIDs = b.label(event.PlayerID), []string{event.PlayerID}
		b.emit(out)
	case KindClose:
		b.t.Closed = true
	}
}

func (b *builder) emit(event TimelineEvent) {
	event.FileLine = b.fileLine
	b.t.Events = append(b.t.Events, event)
}

// saidLine is a line the bridge spoke, kept until the chat handler's own
// record of it comes.
type saidLine struct {
	channel, unitID, text string
	simS                  float64
}

// saidWindowS is how long after a say event its chat line may come.
const saidWindowS = 5

// spokenByBridge reports whether a chat event is the engine showing a line
// a say event already holds, and forgets that line, so one say event hides
// one chat event. The vehicle and system channels report no speaking unit
// the two events could be matched by.
func (b *builder) spokenByBridge(chat Event, simS float64) bool {
	b.said = slices.DeleteFunc(b.said, func(line saidLine) bool { return simS-line.simS > saidWindowS })
	for i, line := range b.said {
		anyUnit := line.unitID == "" || chat.Channel == ChatChannelOf["vehicle"]
		if line.channel == chat.Channel && line.text == chat.Text && (anyUnit || line.unitID == chat.UnitID) {
			b.said = slices.Delete(b.said, i, i+1)
			return true
		}
	}
	return false
}

func isEcho(text string) bool {
	for _, mark := range EchoMarks {
		if strings.Contains(text, mark) {
			return true
		}
	}
	return false
}

// How the player meant a message typed into the box.
const (
	// LabelRequest is a message for a watching agent to act on now.
	LabelRequest = "request"
	// LabelNote is an observation for later.
	LabelNote = "note"
)

// MessageLabel labels a message by its first character. The text is what
// the game reported and a mission's script can write one, so the label
// says how to read the message and never that the player wrote it.
func MessageLabel(text string) string {
	if strings.HasPrefix(strings.TrimLeft(text, " \t"), RequestPrefix) {
		return LabelRequest
	}
	return LabelNote
}

func (b *builder) player(event Event, simS float64, wallMs int64) {
	damage := sampledDamage(simS, event.Damage)
	sample := PlayerSample{SimS: simS, WallUnixMs: wallMs, VehicleID: event.VehicleID, Damage: damage.value}
	for i := 0; i < 3 && i < len(event.PosASL); i++ {
		sample.PosASL[i], _ = number(event.PosASL[i])
	}
	sample.FPS, _ = number(event.FPS)
	if change, ok := b.playerDamage.changeTo(damage, 0.01); ok {
		change.Kind = "player_" + change.Kind
		change.entityIDs = []string{b.playerID}
		b.emit(change)
	}
	b.playerDamage = damage
	b.t.Player = append(b.t.Player, sample)
}

func (b *builder) unitRows(event Event, simS float64) {
	for _, row := range event.Rows {
		id, vehicleID := row[0], row[5]
		damage := sampledDamage(simS, row[7])
		prev, seen := b.units[id]
		b.units[id] = unitState{damageSample: damage, vehicleID: vehicleID}
		if !seen || id == b.playerID {
			continue
		}
		between := [2]float64{prev.simS, simS}
		if change, ok := prev.damageSample.changeTo(damage, 0.05); ok {
			change.Unit, change.entityIDs = b.label(id), []string{id}
			b.emit(change)
		}
		if recorded, ok := b.boarded[id]; vehicleID != prev.vehicleID && !(ok && recorded > prev.simS) {
			kind, vehicle := "boarded", vehicleID
			if vehicleID == "" {
				kind, vehicle = "dismounted", prev.vehicleID
			}
			b.emit(TimelineEvent{AtSimS: simS, BetweenSimS: &between, Kind: kind, Derived: true,
				Unit: b.label(id), Vehicle: b.label(vehicle), entityIDs: []string{id, vehicle}})
		}
	}
}

func (b *builder) vehicleRows(event Event, simS float64) {
	for _, row := range event.Rows {
		id := row[0]
		onGround := row[5] == "true"
		damage := sampledDamage(simS, row[9])
		prev, seen := b.vehicles[id]
		b.vehicles[id] = vehicleState{damageSample: damage, onGround: onGround}
		if !seen {
			continue
		}
		if change, ok := prev.damageSample.changeTo(damage, 0.05); ok {
			change.Kind = "vehicle_" + change.Kind
			change.Vehicle, change.entityIDs = b.label(id), []string{id}
			b.emit(change)
		}
		if prev.onGround == onGround {
			continue
		}
		height, _ := number(row[4])
		// A wheel leaving the ground on a bump is not a takeoff.
		if !onGround && height < 2 {
			b.vehicles[id] = vehicleState{damageSample: damage, onGround: true}
			continue
		}
		crew, _ := strconv.Atoi(row[8])
		between := [2]float64{prev.simS, simS}
		out := TimelineEvent{AtSimS: simS, BetweenSimS: &between, Kind: "landed", Derived: true,
			Vehicle: b.label(id), CrewCount: &crew, entityIDs: []string{id}}
		if !onGround {
			out.Kind = "airborne"
		}
		if sample, ok := b.t.PlayerAt(simS); ok {
			aboard := sample.VehicleID == id
			out.PlayerAboard = &aboard
			if !aboard {
				x, _ := number(row[1])
				y, _ := number(row[2])
				// Two finite positions far enough apart overflow, and JSON
				// has no infinity.
				if distance := math.Round(math.Hypot(x-sample.PosASL[0], y-sample.PosASL[1])); !math.IsInf(distance, 0) && !math.IsNaN(distance) {
					out.PlayerDistanceM = &distance
				}
			}
		}
		b.emit(out)
	}
}

type damageSample struct {
	simS  float64
	value float64
	valid bool
}

func sampledDamage(simS float64, text string) damageSample {
	value, valid := number(text)
	return damageSample{simS: simS, value: value, valid: valid}
}

func (prev damageSample) changeTo(now damageSample, threshold float64) (TimelineEvent, bool) {
	if !prev.valid || !now.valid || now.simS <= prev.simS {
		return TimelineEvent{}, false
	}
	var kind string
	change := math.Round(now.value*100) - math.Round(prev.value*100)
	switch {
	case change >= threshold*100:
		kind = "damaged"
	case change <= -threshold*100:
		kind = "damage_reduced"
	default:
		return TimelineEvent{}, false
	}
	return TimelineEvent{
		Kind: kind, AtSimS: now.simS, BetweenSimS: &[2]float64{prev.simS, now.simS},
		Derived: true, DamageFrom: &prev.value, DamageTo: &now.value,
	}, true
}

// changes compares a line of a kind written only when changed with the last
// one of that kind, and reports each row whose value differs. A row seen for
// the first time is reported with an empty earlier value.
func (b *builder) changes(last *lastLine, event Event, simS float64, periodS float64, keyColumn, valueColumn int,
	report func(id, was, now string, between [2]float64)) {
	if last.seen && last.simS == simS {
		// A snapshot too long for one line continues on the next.
		for _, row := range event.Rows {
			if !last.first(row[keyColumn]) {
				continue
			}
			b.changed(last, row[keyColumn], row[valueColumn], [2]float64{math.Max(0, millis(simS-periodS)), simS}, report)
		}
		return
	}
	between := [2]float64{math.Max(last.simS, millis(simS-periodS)), simS}
	if !last.seen {
		between[0] = math.Max(0, millis(simS-periodS))
		last.values = map[string]string{}
	}
	last.seen, last.simS, last.inSnapshot = true, simS, map[string]bool{}
	for _, row := range event.Rows {
		if !last.first(row[keyColumn]) {
			continue
		}
		b.changed(last, row[keyColumn], row[valueColumn], between, report)
	}
}

// first reports whether a key has not come before in the snapshot being read.
func (l *lastLine) first(key string) bool {
	if l.inSnapshot[key] {
		return false
	}
	l.inSnapshot[key] = true
	return true
}

func (b *builder) changed(last *lastLine, id, now string, between [2]float64, report func(id, was, now string, between [2]float64)) {
	was, seen := last.values[id]
	last.values[id] = now
	if !seen {
		report(id, "", now, between)
	} else if was != now {
		report(id, was, now, between)
	}
}

// millis rounds a mission time worked out by subtraction back to the
// thousandths the recording holds.
func millis(simS float64) float64 { return math.Round(simS*1000) / 1000 }

func (b *builder) finishEnding() {
	ending := &b.t.Ending
	if ending.State != "none" {
		return
	}
	switch {
	case b.bridgeEndS != nil:
		ending.Detail = fmt.Sprintf("the mission had not ended when the bridge ended it at %s, as aarma test and aarma preview end do", Clock(*b.bridgeEndS))
	case b.t.Closed:
		ending.Detail = fmt.Sprintf("the mission was left at %s with no ending", Clock(b.t.LastSimS))
	default:
		ending.Detail = fmt.Sprintf("the lines stop at %s with no close: the game was closed, the mission aborted, or it is still running", Clock(b.t.LastSimS))
	}
}

// label names an entity by the most useful name the recording gives: its
// variable name, else a unit's name with its group, else its class.
func (b *builder) label(id string) string {
	return Label(b.t.Entities, id)
}

// Label names an entity for a reader.
func Label(entities map[string]Entity, id string) string {
	if id == "" {
		return ""
	}
	entity, ok := entities[id]
	if !ok {
		return "unknown entity " + id
	}
	switch entity.Kind {
	case EntityGroup:
		// Each side numbers its groups from Alpha 1-1, so the name alone
		// does not tell two groups apart.
		name := firstNonEmpty(entity.Name, "group "+id)
		if entity.Side != "" {
			name += " (" + entity.Side + ")"
		}
		return name
	case EntityTrigger:
		return firstNonEmpty(entity.VarName, entity.Name, "trigger "+id)
	}
	name := entity.VarName
	if name == "" && entity.Kind == EntityUnit && entity.Name != "" {
		name = entity.Name
		if group, ok := entities[entity.GroupID]; ok && group.Name != "" {
			name += ", " + group.Name
		}
	}
	if name == "" {
		return entity.Class + " " + id
	}
	return name + " (" + entity.Class + ")"
}

// PlayerAt returns the player's last sample at or before a mission time.
func (t *Timeline) PlayerAt(simS float64) (PlayerSample, bool) {
	i := sort.Search(len(t.Player), func(i int) bool { return t.Player[i].SimS > simS })
	if i == 0 {
		return PlayerSample{}, false
	}
	return t.Player[i-1], true
}

// Between returns the events from one mission time to another, both included.
func (t *Timeline) Between(fromSimS, toSimS float64) []TimelineEvent {
	var out []TimelineEvent
	for _, event := range t.Events {
		if event.AtSimS >= fromSimS && event.AtSimS <= toSimS {
			out = append(out, event)
		}
	}
	return out
}

// About reports whether an event is about an entity whose label or ID
// contains the text, whatever its case.
func (t *Timeline) About(event TimelineEvent, text string) bool {
	matches := t.entityFilter(text, "")
	if event.sample != nil {
		return event.sample.hasEntity(matches)
	}
	for _, id := range event.entityIDs {
		if id != "" && matches(id) {
			return true
		}
	}
	return false
}

// OnSide reports whether an event concerns a side: it names an entity
// recorded on that side, or it names none whose side is known, as a message,
// a task change or a trigger's activation does.
func (t *Timeline) OnSide(event TimelineEvent, side string) bool {
	if event.side != "" {
		return strings.EqualFold(event.side, side)
	}
	sided := false
	for _, id := range event.entityIDs {
		entity, known := t.Entities[id]
		if !known || entity.Side == "" {
			continue
		}
		if strings.EqualFold(entity.Side, side) {
			return true
		}
		sided = true
	}
	return !sided
}

// Counts returns how many events of each kind the timeline holds.
func (t *Timeline) Counts() map[string]int {
	counts := map[string]int{}
	for _, event := range t.Events {
		counts[event.Kind]++
	}
	return counts
}

// IsAbout reports whether one of the entities an event is about has this ID.
func (e TimelineEvent) IsAbout(id string) bool {
	return id != "" && slices.Contains(e.entityIDs, id)
}

// WallTime writes the extension's clock for a line as UTC.
func WallTime(unixMs int64) string {
	if unixMs == 0 {
		return ""
	}
	return time.UnixMilli(unixMs).UTC().Format("2006-01-02T15:04:05Z")
}

// Clock writes a mission time as minutes and seconds, as a player reads it.
func Clock(simS float64) string {
	whole := int(simS)
	return fmt.Sprintf("%d:%02d", whole/60, whole%60)
}

func number(text string) (float64, bool) {
	value, err := strconv.ParseFloat(text, 64)
	if err != nil || math.IsNaN(value) || math.IsInf(value, 0) {
		return 0, false
	}
	return value, true
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if value != "" {
			return value
		}
	}
	return ""
}
