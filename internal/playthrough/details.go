package playthrough

import (
	"math"
	"slices"
	"sort"
)

type GroupOrder struct {
	Leader          string      `json:"leader,omitempty"`
	Command         string      `json:"command,omitempty"`
	WaypointType    string      `json:"waypoint_type,omitempty"`
	WaypointPosASLM *[3]float64 `json:"waypoint_pos_asl_m,omitempty"`
	PreviousPosASLM *[3]float64 `json:"previous_pos_asl_m,omitempty"`
	LeaderMovedM    *float64    `json:"leader_moved_m,omitempty"`
}

type Marker struct {
	Name      string      `json:"name"`
	Shape     string      `json:"shape,omitempty"`
	Type      string      `json:"type,omitempty"`
	Color     string      `json:"color,omitempty"`
	Alpha     *float64    `json:"alpha,omitempty"`
	PositionM *[2]float64 `json:"position_m,omitempty"`
}

type observedRow struct {
	simS  float64
	cells []string
}

type observedRows struct {
	atSimS         float64
	completeAtSimS *float64
	rows           map[string]observedRow
	cut            bool
}

func (b *builder) observeRows(event Event, out TimelineEvent) {
	simS := out.AtSimS
	state := b.observations[event.K]
	if state == nil || simS < state.atSimS {
		state = &observedRows{rows: map[string]observedRow{}}
		b.observations[event.K] = state
	}
	cut := event.RowsCut == "true"
	if cut && !state.cut {
		cap := out
		cap.Kind, cap.Mode, cap.RowsCut = "sample_capped", string(event.K), true
		b.emit(cap)
	}
	seen := make(map[string]bool, len(event.Rows))
	for _, row := range event.Rows {
		id := row[0]
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		prev := state.rows[id]
		first := prev.cells == nil
		fromSimS := state.completeAtSimS
		if !first {
			fromSimS = &prev.simS
		}
		if first || !slices.Equal(prev.cells, row) {
			item := observation(out, fromSimS, row, prev.cells)
			b.emitObservation(item)
		}
		state.rows[id] = observedRow{simS, row}
	}
	if !cut {
		b.missingRows(out, state, seen)
		state.completeAtSimS = &simS
	}
	state.atSimS, state.cut = simS, cut
}

func (b *builder) missingRows(out TimelineEvent, state *observedRows, seen map[string]bool) {
	var missing []string
	for id := range state.rows {
		if !seen[id] {
			missing = append(missing, id)
		}
	}
	sort.Strings(missing)
	for _, id := range missing {
		prev := state.rows[id]
		item := observation(out, &prev.simS, prev.cells, nil)
		item.Action = "absent"
		b.emitObservation(item)
		delete(state.rows, id)
	}
}

func observation(out TimelineEvent, fromSimS *float64, row, prev []string) TimelineEvent {
	if fromSimS != nil {
		out.Derived = true
		out.BetweenSimS = &[2]float64{*fromSimS, out.AtSimS}
	}
	out.Action = "observed"
	if prev != nil {
		out.Action = "changed"
	}
	switch Kind(out.Kind) {
	case KindGroupOrders:
		out.Kind = "group_order"
		out.Group, out.Unit = row[0], row[1]
		out.entityIDs = []string{row[0], row[1]}
		order := &GroupOrder{Leader: row[1], Command: row[5], WaypointType: row[6], WaypointPosASLM: point(row[7:10])}
		out.PosASLM = point(row[2:5])
		if len(prev) > 0 && prev[1] == row[1] && out.PosASLM != nil {
			if previous := point(prev[2:5]); previous != nil {
				movedM := math.Hypot(out.PosASLM[0]-previous[0], out.PosASLM[1]-previous[1])
				if !math.IsInf(movedM, 0) {
					order.PreviousPosASLM, order.LeaderMovedM = previous, &movedM
				}
			}
		}
		out.Order = order
	case KindMarkers:
		out.Kind, out.Text = "marker", row[1]
		marker := &Marker{Name: row[0], Shape: row[2], Type: row[3], Color: row[4], Alpha: observedNumber(row[5])}
		eastM, northM := observedNumber(row[6]), observedNumber(row[7])
		if eastM != nil && northM != nil {
			marker.PositionM = &[2]float64{*eastM, *northM}
		}
		out.Marker = marker
	case KindSounds:
		out.Kind, out.Sound = "sound", row[1]
	}
	return out
}

func (b *builder) emitObservation(item TimelineEvent) {
	if item.Order != nil {
		item.Group, item.Unit = b.label(item.Group), b.label(item.Unit)
		item.Order.Leader = item.Unit
	}
	b.emit(item)
}
