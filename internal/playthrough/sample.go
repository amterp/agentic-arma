package playthrough

import "strings"

const SamplePrefix = "sample_"

type recordedSample struct {
	record   *Record
	playerID string
}

func sampleEvent(record *Record, playerID string) (TimelineEvent, bool) {
	event := &record.Event
	switch event.K {
	case KindPlayer:
		if len(event.PosASL) != 3 {
			return TimelineEvent{}, false
		}
	case KindUnits, KindVehicles, KindGroups, KindGroupOrders:
		if len(event.Rows) == 0 {
			return TimelineEvent{}, false
		}
	default:
		return TimelineEvent{}, false
	}
	simS, ok := number(event.SimS)
	if !ok {
		return TimelineEvent{}, false
	}
	return TimelineEvent{
		AtSimS: simS, Kind: SamplePrefix + string(event.K), RowsCut: event.RowsCut == "true",
		FileLine: record.FileLine, WallUnixMs: record.WallUnixMs,
		sample: &recordedSample{record: record, playerID: playerID},
	}, true
}

func (s recordedSample) hasEntity(matches func(string) bool) bool {
	event := &s.record.Event
	if event.K == KindPlayer {
		return matches(s.playerID)
	}
	for _, row := range event.Rows {
		if matches(row[0]) {
			return true
		}
	}
	return false
}

// IncludeSampleRows prepares the selected rows of a sample entry for output.
func (t *Timeline) IncludeSampleRows(event *TimelineEvent, entity string) {
	t.includeSampleRows(event, entity, "")
}

func (t *Timeline) includeSampleRows(entry *TimelineEvent, entity, side string) {
	if entry.sample == nil {
		return
	}
	entry.Rows = nil
	matches := t.entityFilter(entity, side)
	event, playerID := &entry.sample.record.Event, entry.sample.playerID
	add := func(id string, row map[string]string) {
		if entity, known := t.Entities[id]; known {
			row["name"], row["side"] = Label(t.Entities, id), entity.Side
		}
		entry.Rows = append(entry.Rows, row)
	}
	if event.K == KindPlayer {
		if matches(playerID) {
			row := map[string]string{"id": playerID, "x": event.PosASL[0], "y": event.PosASL[1],
				"z": event.PosASL[2], "dir": event.Dir, "vehicle_id": event.VehicleID, "damage": event.Damage}
			for name, value := range map[string]string{
				"camera_mode": string(event.CameraMode), "camera_pos_asl_m": string(event.CameraPosASLM),
				"view_direction": string(event.ViewDirection), "aim_direction": string(event.AimDirection),
				"vehicle_damage": string(event.VehicleDamage), "cursor_id": string(event.CursorID),
			} {
				if value != "" {
					row[name] = value
				}
			}
			if event.CursorID != "" {
				row["cursor_target"] = Label(t.Entities, string(event.CursorID))
			}
			add(playerID, row)
		}
		return
	}
	columns := Kinds[event.K].Columns
	for _, cells := range event.Rows {
		if !matches(cells[0]) {
			continue
		}
		row := make(map[string]string, len(columns)+2)
		for i, column := range columns {
			row[column] = cells[i]
		}
		add(cells[0], row)
	}
}

func (t *Timeline) entityFilter(text, side string) func(string) bool {
	text = strings.ToLower(text)
	return func(id string) bool {
		if side != "" && !strings.EqualFold(t.Entities[id].Side, side) {
			return false
		}
		return text == "" || strings.Contains(strings.ToLower(id), text) ||
			strings.Contains(strings.ToLower(Label(t.Entities, id)), text)
	}
}
