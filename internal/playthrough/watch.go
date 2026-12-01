package playthrough

import (
	"maps"
	"math"
	"slices"
	"strconv"
	"strings"
)

// Kinds only a watch gives: the two signals it works out and the samples it
// passes on.
const (
	KindStill = "still"
	KindQuiet = "quiet"

	SamplePrefix = "sample_"
)

// StillRadiusM is how far a group's leader may move and still count as
// standing still.
const StillRadiusM = 10

// WatchOptions choose what a watch gives. Kinds, Requests, the two signals
// and Samples each add events; Entity and Side then narrow them.
type WatchOptions struct {
	// Kinds are the event kinds wanted; none means every kind.
	Kinds []string
	// Requests narrows the player's messages to requests and gives them
	// beside any Kinds; with no Kinds it leaves only those.
	Requests   bool
	Samples    bool
	ChatNoText bool
	// StillS and QuietS turn a signal on when above zero.
	StillS float64
	QuietS float64
	// Entity and Side keep an event that names a matching entity, and
	// every event that names none.
	Entity string
	Side   string
}

// PrintsRequests reports whether a request the player types would be given.
func (o WatchOptions) PrintsRequests() bool {
	return o.Requests || len(o.Kinds) == 0 || slices.Contains(o.Kinds, string(KindFeedback))
}

// WatchEvent is a timeline event, or one sample with a row per entity.
type WatchEvent struct {
	TimelineEvent
	// Rows are a sample's rows, each cell under its column's name as the
	// recording format spells it, with the entity's name and side added.
	Rows []map[string]string `json:"rows,omitempty"`
}

type stillGroup struct {
	leaderID string
	anchor   [3]float64
	sinceS   float64
	told     bool
}

// Watcher follows a recording and gives the events a watch asked for.
type Watcher struct {
	options  WatchOptions
	follower *Follower

	positions map[string][3]float64
	dead      map[string]bool
	// groups holds each group's row of the last groups sample. The addon
	// writes that sample only when a group changes, so a group that
	// stands still is judged when the units are sampled.
	groups [][]string
	// groupsAtS is the mission time of the groups sample held. A sample
	// of many rows comes as several lines with one time.
	groupsAtS float64
	// sampledAtS is when each unit's position was last read.
	sampledAtS map[string]float64
	still      map[string]*stillGroup

	lastKillS float64
	quietTold bool
}

func NewWatcher(header Line, open Event, options WatchOptions) *Watcher {
	return &Watcher{options: options, follower: NewFollower(header, open),
		positions: map[string][3]float64{}, dead: map[string]bool{}, sampledAtS: map[string]float64{}, still: map[string]*stillGroup{}}
}

// Timeline is the recording as far as it has been followed.
func (w *Watcher) Timeline() *Timeline { return w.follower.Timeline() }

// Add takes the next record and returns what the watch gives for it.
func (w *Watcher) Add(record Record) []WatchEvent {
	var out []WatchEvent
	for _, event := range w.follower.Add(record) {
		if w.wanted(event) && w.concerns(event) {
			out = append(out, WatchEvent{TimelineEvent: event})
		}
	}
	if record.UnknownKind {
		return out
	}
	simS, _ := number(record.Event.SimS)
	for _, event := range w.signals(record.Event, simS) {
		event.FileLine, event.WallUnixMs = record.FileLine, record.WallUnixMs
		if w.concerns(event) {
			out = append(out, WatchEvent{TimelineEvent: event})
		}
	}
	if w.options.Samples {
		if sample, ok := w.sample(record, simS); ok {
			out = append(out, sample)
		}
	}
	return out
}

func (w *Watcher) wanted(event TimelineEvent) bool {
	kinds := w.options.Kinds
	if w.options.Requests && !slices.Contains(kinds, string(KindFeedback)) {
		kinds = append(slices.Clone(kinds), string(KindFeedback))
	}
	switch {
	case len(kinds) > 0 && !slices.Contains(kinds, event.Kind):
		return false
	case w.options.Requests && event.Kind == string(KindFeedback) && event.Label != LabelRequest:
		return false
	// Naming the kind asks for it as plainly as the flag does.
	case event.Kind == ChatNoText && !w.options.ChatNoText && !slices.Contains(kinds, ChatNoText):
		return false
	}
	return true
}

func (w *Watcher) concerns(event TimelineEvent) bool {
	timeline := w.follower.b.t
	if w.options.Side != "" && !timeline.OnSide(event, w.options.Side) {
		return false
	}
	if w.options.Entity == "" {
		return true
	}
	named := slices.ContainsFunc(event.entityIDs, func(id string) bool { return id != "" })
	return !named || timeline.About(event, w.options.Entity)
}

func (w *Watcher) concernsEntity(id string) bool {
	timeline := w.follower.b.t
	if w.options.Side != "" && !strings.EqualFold(timeline.Entities[id].Side, w.options.Side) {
		return false
	}
	text := strings.ToLower(w.options.Entity)
	return text == "" || strings.Contains(strings.ToLower(id), text) || strings.Contains(strings.ToLower(Label(timeline.Entities, id)), text)
}

func cell(row []string, kind Kind, column string) string {
	if i := slices.Index(Kinds[kind].Columns, column); i >= 0 && i < len(row) {
		return row[i]
	}
	return ""
}

func position(x, y, z string) (at [3]float64) {
	at[0], _ = number(x)
	at[1], _ = number(y)
	at[2], _ = number(z)
	return at
}

func (w *Watcher) signals(event Event, simS float64) []TimelineEvent {
	var out []TimelineEvent
	b := w.follower.b
	switch event.K {
	case KindPlayer:
		if len(event.PosASL) == 3 && b.playerID != "" {
			w.positions[b.playerID] = position(event.PosASL[0], event.PosASL[1], event.PosASL[2])
			w.sampledAtS[b.playerID] = simS
		}
	case KindUnits:
		for _, row := range event.Rows {
			id := cell(row, KindUnits, "id")
			w.positions[id] = position(cell(row, KindUnits, "x"), cell(row, KindUnits, "y"), cell(row, KindUnits, "z"))
			w.dead[id] = cell(row, KindUnits, "alive") == "false"
			w.sampledAtS[id] = simS
		}
		// By the time units are sampled again, every line of the last
		// groups sample has come, so a group missing from it is gone.
		listed := map[string]bool{}
		for _, row := range w.groups {
			listed[cell(row, KindGroups, "id")] = true
		}
		maps.DeleteFunc(w.still, func(id string, _ *stillGroup) bool { return !listed[id] })
		out = w.stillGroups(simS)
	case KindKill:
		w.lastKillS, w.quietTold = simS, false
	case KindGroups:
		if w.groups != nil && simS == w.groupsAtS {
			w.groups = append(w.groups, event.Rows...)
		} else {
			w.groups, w.groupsAtS = slices.Clone(event.Rows), simS
		}
		out = w.stillGroups(simS)
	}
	if w.options.QuietS > 0 && !w.quietTold && simS-w.lastKillS >= w.options.QuietS {
		w.quietTold = true
		out = append(out, TimelineEvent{AtSimS: simS, BetweenSimS: &[2]float64{w.lastKillS, simS}, Kind: KindQuiet, Derived: true})
	}
	return out
}

func (w *Watcher) stillGroups(simS float64) []TimelineEvent {
	if w.options.StillS <= 0 {
		return nil
	}
	var out []TimelineEvent
	for _, row := range w.groups {
		if still, ok := w.stillGroup(row, simS); ok {
			out = append(out, still)
		}
	}
	return out
}

func (w *Watcher) stillGroup(row []string, simS float64) (TimelineEvent, bool) {
	id, leaderID := cell(row, KindGroups, "id"), cell(row, KindGroups, "leader_id")
	at, placed := w.positions[leaderID]
	// A leader whose line of this sample has not come yet is judged when
	// it has: its position here is five seconds old.
	if placed && w.sampledAtS[leaderID] != simS {
		return TimelineEvent{}, false
	}
	if !placed || w.dead[leaderID] || cell(row, KindGroups, "unit_count") == "0" {
		delete(w.still, id)
		return TimelineEvent{}, false
	}
	group := w.still[id]
	if group == nil || group.leaderID != leaderID || math.Hypot(at[0]-group.anchor[0], at[1]-group.anchor[1]) >= StillRadiusM {
		w.still[id] = &stillGroup{leaderID: leaderID, anchor: at, sinceS: simS}
		return TimelineEvent{}, false
	}
	if group.told || simS-group.sinceS < w.options.StillS {
		return TimelineEvent{}, false
	}
	group.told = true
	b := w.follower.b
	still := TimelineEvent{AtSimS: simS, BetweenSimS: &[2]float64{group.sinceS, simS}, Kind: KindStill, Derived: true,
		Group: b.label(id), Unit: b.label(leaderID), Behaviour: cell(row, KindGroups, "behaviour"), PosASLM: &at,
		entityIDs: []string{id, leaderID}}
	if index, err := strconv.Atoi(cell(row, KindGroups, "current_waypoint")); err == nil {
		still.WaypointIndex = &index
	}
	return still, true
}

func (w *Watcher) sample(record Record, simS float64) (WatchEvent, bool) {
	event := record.Event
	sample := WatchEvent{TimelineEvent: TimelineEvent{AtSimS: simS, Kind: SamplePrefix + string(event.K),
		FileLine: record.FileLine, WallUnixMs: record.WallUnixMs}}
	entities := w.follower.b.t.Entities
	add := func(id string, row map[string]string) {
		if !w.concernsEntity(id) {
			return
		}
		if entity, known := entities[id]; known {
			row["name"], row["side"] = Label(entities, id), entity.Side
		}
		sample.Rows = append(sample.Rows, row)
	}
	switch event.K {
	case KindPlayer:
		if len(event.PosASL) != 3 {
			return sample, false
		}
		id := w.follower.b.playerID
		add(id, map[string]string{"id": id, "x": event.PosASL[0], "y": event.PosASL[1], "z": event.PosASL[2],
			"dir": event.Dir, "vehicle_id": event.VehicleID, "damage": event.Damage})
	case KindUnits, KindVehicles, KindGroups:
		columns := Kinds[event.K].Columns
		for _, cells := range event.Rows {
			row := make(map[string]string, len(columns)+2)
			for i, column := range columns {
				row[column] = cells[i]
			}
			add(row["id"], row)
		}
	default:
		return sample, false
	}
	return sample, len(sample.Rows) > 0
}
