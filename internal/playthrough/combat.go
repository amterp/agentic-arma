package playthrough

import "strconv"

type CombatObservation struct {
	ShotID             string      `json:"shot_id,omitempty"`
	Source             string      `json:"source,omitempty"`
	Attribution        string      `json:"attribution,omitempty"`
	AmmoClass          string      `json:"ammo_class,omitempty"`
	ShotOriginASLM     *[3]float64 `json:"shot_origin_asl_m,omitempty"`
	ImpactPositionASLM *[3]float64 `json:"impact_position_asl_m,omitempty"`
	SourcePositionASLM *[3]float64 `json:"source_position_asl_m,omitempty"`
	Damage             *float64    `json:"damage,omitempty"`
	PassDistanceM      *float64    `json:"pass_distance_m,omitempty"`
}

type combatShot struct {
	simS       float64
	source     string
	instigator string
	posASLM    *[3]float64
}

type impactTarget struct {
	shotID string
	target string
	mode   string
}

func (b *builder) combat(record Record, out TimelineEvent) {
	event := &record.Event
	seenHits := map[[8]string]bool{}
	for _, row := range event.Rows {
		observedSimS, ok := number(row[0])
		if !ok || observedSimS < 0 {
			continue
		}
		item := out
		item.AtSimS = observedSimS
		item.Combat = &CombatObservation{}
		var shotID, source, instigator, target string
		switch event.K {
		case KindShot:
			shotID, source, instigator, item.Combat.AmmoClass = row[1], row[2], row[3], row[4]
			item.Combat.ShotOriginASLM = point(row[5:8])
			if shotID != "" {
				b.shots[shotID] = combatShot{observedSimS, source, instigator, item.Combat.ShotOriginASLM}
			}
		case KindImpact:
			shotID, target, source, instigator, item.Combat.AmmoClass = row[1], row[2], row[3], row[4], row[5]
			item.Combat.ImpactPositionASLM = point(row[6:9])
			item.Mode = row[9]
			if shotID != "" && target != "" {
				key := impactTarget{shotID, target, item.Mode}
				if b.impacts[key] {
					continue
				}
				b.impacts[key] = true
			}
		case KindHit:
			if seenHits[[8]string(row)] {
				continue
			}
			seenHits[[8]string(row)] = true
			target, source, instigator = row[1], row[2], row[3]
			item.Combat.Damage = observedNumber(row[4])
			item.Combat.SourcePositionASLM = point(row[5:8])
		case KindSuppression:
			shotID, target, source, instigator, item.Combat.AmmoClass = row[1], row[2], row[3], row[4], row[5]
			item.Combat.PassDistanceM = observedNumber(row[6])
			item.Combat.SourcePositionASLM = point(row[7:10])
		}
		item.Combat.ShotID = shotID
		if event.K != KindShot {
			item.Combat.Attribution = "unattributed"
			if source != "" || instigator != "" {
				item.Combat.Attribution = "engine_reported"
			}
			shot, linked := b.shots[shotID]
			if shotID != "" && linked && shot.simS <= observedSimS {
				item.Combat.Attribution = "linked_shot"
				item.Combat.ShotOriginASLM = shot.posASLM
				source = firstNonEmpty(source, shot.source)
				instigator = firstNonEmpty(instigator, shot.instigator)
			}
		}
		item.Combat.Source = b.label(source)
		item.Instigator = b.label(instigator)
		item.entityIDs = []string{target, source, instigator}
		if target != "" && b.t.Entities[target].Kind == EntityVehicle {
			item.Vehicle = b.label(target)
		} else {
			item.Unit = b.label(target)
		}
		b.emit(item)
	}
}

func (b *builder) captureLimit(event Event, out TimelineEvent) {
	for _, row := range event.Rows {
		omitted, err := strconv.Atoi(row[1])
		if err != nil || omitted <= 0 {
			continue
		}
		item := out
		item.Mode = row[0]
		item.Omitted = omitted
		item.BetweenSimS = &[2]float64{out.AtSimS, out.AtSimS + 1}
		b.emit(item)
	}
}

func observedNumber(text string) *float64 {
	value, ok := number(text)
	if !ok {
		return nil
	}
	return &value
}

func point(cells []string) *[3]float64 {
	if len(cells) != 3 {
		return nil
	}
	var position [3]float64
	for i, cell := range cells {
		value, ok := number(cell)
		if !ok {
			return nil
		}
		position[i] = value
	}
	return &position
}
