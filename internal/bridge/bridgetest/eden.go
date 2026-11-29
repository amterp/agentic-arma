package bridgetest

import (
	"encoding/json"
	"maps"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/amterp/agentic-arma/internal/bridge/protocol"
	"github.com/amterp/agentic-arma/internal/eden"
)

type edenEntity struct {
	kind, class    string
	groupID, index int
	layerID        int
	// vehicleID is the vehicle a unit placed as crew sits in, or -1.
	vehicleID int
}

// Crew lists the units placed as a vehicle's crew.
func (e *Editor) Crew(vehicleID int) []int {
	var crew []int
	for _, id := range slices.Sorted(maps.Keys(e.edges)) {
		if e.edges[id].kind == "object" && e.edges[id].vehicleID == vehicleID {
			crew = append(crew, id)
		}
	}
	return crew
}

func (e *Editor) add(kind, class string, groupID, index int, position protocol.Value) int {
	id := e.nextID
	e.nextID++
	e.edges[id] = edenEntity{kind: kind, class: class, groupID: groupID, index: index, layerID: -1, vehicleID: -1}
	e.Entities[id] = map[string]protocol.Value{"position": position, "name": {Kind: "s"}}
	if kind == "trigger" {
		maps.Copy(e.Entities[id], eden.TriggerDefaults())
	}
	if kind == "object" {
		e.Entities[id]["init"] = protocol.Value{Kind: "s"}
	}
	if kind == "marker" {
		e.Entities[id]["markerName"] = protocol.Value{Kind: "s", Text: "marker_" + strconv.Itoa(id)}
		e.Entities[id]["text"] = protocol.Value{Kind: "s"}
	}
	if class == soldierClass {
		e.Entities[id][eden.Player] = protocol.Value{Kind: "b"}
		e.Entities[id][eden.Playable] = protocol.Value{Kind: "b"}
	}
	return id
}

const soldierClass = "B_Soldier_F"

func (e *Editor) roles(named []int) ([]protocol.EdenRole, bool) {
	ids := slices.Clone(named)
	more := false
	for _, id := range slices.Sorted(maps.Keys(e.Entities)) {
		held := e.Entities[id]
		if _, isUnit := held[eden.Player]; isUnit && !slices.Contains(named, id) && (held[eden.Player].Bool || held[eden.Playable].Bool) {
			if len(ids) < protocol.MaxEdenRoles {
				ids = append(ids, id)
			} else {
				more = true
			}
		}
	}
	roles := make([]protocol.EdenRole, len(ids))
	for i, id := range ids {
		roles[i] = protocol.EdenRole{EntityID: id, Player: e.Entities[id][eden.Player].Bool, Playable: e.Entities[id][eden.Playable].Bool}
	}
	return roles, more
}

// missionAttributes are the mission attributes the fake knows, keyed by
// section and name. The engine has many more; these are the ones the typed
// commands write. Their values here are invented.
func (e *Editor) missionAttributes() map[string]protocol.Value {
	if e.mission == nil {
		array := func(numbers ...float32) protocol.Value {
			items := make([]protocol.Value, len(numbers))
			for i, number := range numbers {
				items[i] = protocol.Number(number)
			}
			return protocol.Value{Kind: "a", Items: items}
		}
		e.mission = map[string]protocol.Value{}
		for name, value := range map[string]protocol.Value{
			eden.IntelDate: array(2035, 6, 24), eden.IntelTimeH: protocol.Number(12), eden.IntelForecastAfterS: protocol.Number(1800),
			eden.IntelOvercast: protocol.Number(0.25), eden.IntelOvercastForecast: protocol.Number(0.25),
			eden.IntelFog: array(0, 0, 0), eden.IntelFogForecast: array(0, 0, 0),
			eden.IntelRainForced: {Kind: "b"}, eden.IntelRain: protocol.Number(0), eden.IntelRainForecast: protocol.Number(0),
		} {
			e.mission[eden.Intel+"/"+name] = value
		}
	}
	return e.mission
}

// MissionAttribute is what the fake's mission holds under a section and a
// name, and whether it knows the name.
func (e *Editor) MissionAttribute(section, name string) (protocol.Value, bool) {
	for key, held := range e.missionAttributes() {
		if strings.EqualFold(key, section+"/"+name) {
			return held, true
		}
	}
	return protocol.Value{}, false
}

// The engine takes a mission attribute's name in any letter case.
func (e *Editor) setMissionAttribute(section, name string, value protocol.Value) {
	for key := range e.missionAttributes() {
		if strings.EqualFold(key, section+"/"+name) {
			e.mission[key] = value
		}
	}
}

// edenLink is one connection, under the engine's class name.
type edenLink struct {
	class    string
	from, to int
}

// Linked reports whether a connection of the engine's class joins two
// entities, in either order.
func (e *Editor) Linked(class string, a, b int) bool {
	return slices.ContainsFunc(e.links, func(link edenLink) bool {
		return link.class == class && ((link.from == a && link.to == b) || (link.from == b && link.to == a))
	})
}

func (e *Editor) unlink(drop func(edenLink) bool) {
	e.links = slices.DeleteFunc(e.links, drop)
}

func (e *Editor) hasOwner(triggerID int) bool {
	return slices.ContainsFunc(e.links, func(link edenLink) bool { return link.class == "TriggerOwner" && link.to == triggerID })
}

// write stores a value the way the engine does and returns what the entity
// then holds: nil under a name the entity has no attribute for.
func (e *Editor) write(id int, attribute string, value protocol.Value) protocol.Value {
	attributes := e.Entities[id]
	if attribute == "position" && value.Kind == "a" && len(value.Items) == 3 {
		// A copy, so the caller's received value stays what was sent.
		value.Items = slices.Clone(value.Items)
		value = e.placePosition(value)
	}
	if _, isUnit := attributes[eden.Player]; isUnit && (attribute == eden.Player || attribute == eden.Playable) {
		value = protocol.Value{Kind: "b", Bool: value.Kind == "b" && value.Bool}
		if attribute == eden.Player && value.Bool {
			// One unit is the player: the engine clears it on the other.
			for _, other := range e.Entities {
				if _, isUnit := other[eden.Player]; isUnit {
					other[eden.Player] = protocol.Value{Kind: "b"}
				}
			}
		}
	}
	if held, known := eden.HeldTrigger(attribute, value, e.hasOwner(id)); known && e.edges[id].kind == "trigger" {
		attributes[attribute] = held
		if attribute == eden.TriggerType {
			attributes[eden.TriggerEffectCondition] = held
		}
	} else if _, known := attributes[attribute]; known {
		attributes[attribute] = stored(attribute, value)
	}
	if held, known := attributes[attribute]; known {
		return held
	}
	return protocol.Value{Kind: "nil"}
}

func edenPosition(xM, yM, zM float32) protocol.Value {
	return protocol.Value{Kind: "a", Items: []protocol.Value{protocol.Number(xM), protocol.Number(yM), protocol.Number(zM)}}
}

// AddScenery seeds a sequence of named editor objects for paging tests.
func (e *Editor) AddScenery(count, layerID int, label string) {
	for i := range count {
		id := e.add("object", "Land_HelipadEmpty_F", -1, -1, edenPosition(float32(i), 25, 0))
		entity := e.edges[id]
		entity.layerID = layerID
		e.edges[id] = entity
		e.Entities[id]["name"] = protocol.Value{Kind: "s", Text: label + strconv.Itoa(i)}
	}
}

func (e *Editor) row(id int) protocol.EdenEntity {
	meta := e.edges[id]
	return protocol.EdenEntity{EntityID: id, Kind: meta.kind, ClassName: meta.class,
		LayerID: meta.layerID, Name: e.Entities[id]["name"].Text,
		PositionATLM: e.Entities[id]["position"], GroupID: meta.groupID, Index: meta.index}
}

// Scene is every entity an Editor holds, as a mission file would keep it.
type Scene struct {
	entities map[int]map[string]protocol.Value
	edges    map[int]edenEntity
	links    []edenLink
	mission  map[string]protocol.Value
	nextID   int
}

// Scene copies what the editor holds, for a test's stand-in mission file.
func (e *Editor) Scene() Scene {
	scene := Scene{entities: make(map[int]map[string]protocol.Value), edges: maps.Clone(e.edges), links: slices.Clone(e.links),
		mission: maps.Clone(e.missionAttributes()), nextID: e.nextID}
	for id, attributes := range e.Entities {
		scene.entities[id] = maps.Clone(attributes)
	}
	return scene
}

// SetScene replaces what the editor holds, as loading a mission file does.
func (e *Editor) SetScene(scene Scene) {
	// Copied again, so that one saved scene can be loaded more than once.
	loaded := (&Editor{Entities: scene.entities, edges: scene.edges, links: scene.links, mission: scene.mission, nextID: scene.nextID}).Scene()
	e.Entities, e.edges, e.links, e.nextID, e.undoDelete = loaded.entities, loaded.edges, loaded.links, loaded.nextID, nil
	e.mission = loaded.mission
}

// Rows lists every entity in Eden ID order.
func (e *Editor) Rows() []protocol.EdenEntity {
	ids := slices.Sorted(maps.Keys(e.edges))
	rows := make([]protocol.EdenEntity, len(ids))
	for i, id := range ids {
		rows[i] = e.row(id)
	}
	return rows
}

func (e *Editor) counts() map[string]int {
	counts := make(map[string]int)
	for _, kind := range protocol.EdenKinds {
		if kind != "" {
			counts[kind] = 0
		}
	}
	for _, entity := range e.edges {
		counts[entity.kind]++
	}
	return counts
}

func (e *Editor) groupRefs(ids []int) []protocol.EdenGroupRef {
	groups := make([]protocol.EdenGroupRef, 0, len(ids))
	for _, id := range ids {
		groups = append(groups, protocol.EdenGroupRef{GroupID: id, Found: e.edges[id].kind == "group"})
	}
	return groups
}

func (e *Editor) delete(id int) {
	meta := e.edges[id]
	if meta.kind == "group" {
		for childID, child := range e.edges {
			if child.groupID == id {
				delete(e.edges, childID)
				delete(e.Entities, childID)
			}
		}
	}
	delete(e.edges, id)
	delete(e.Entities, id)
	e.unlink(func(link edenLink) bool {
		_, fromExists := e.edges[link.from]
		_, toExists := e.edges[link.to]
		return !fromExists || !toExists
	})
	if meta.kind == "object" {
		e.deleteEmptyGroup(meta.groupID)
	}
	if meta.kind == "waypoint" {
		for id, point := range e.edges {
			if point.kind == "waypoint" && point.groupID == meta.groupID && point.index > meta.index {
				point.index--
				e.edges[id] = point
			}
		}
	}
}

func (e *Editor) deleteEmptyGroup(id int) {
	if e.edges[id].kind != "group" {
		return
	}
	for _, entity := range e.edges {
		if entity.kind == "object" && entity.groupID == id {
			return
		}
	}
	e.delete(id)
}

func (e *Editor) page(result protocol.Result, limit int, ids []int) protocol.EdenPageReply {
	reply := protocol.EdenPageReply{Result: result, Entities: []protocol.EdenEntity{}, More: len(ids) > limit}
	for _, id := range ids[:min(limit, len(ids))] {
		reply.Entities = append(reply.Entities, e.row(id))
	}
	return reply
}

func (e *Editor) operateScene(op protocol.Operation, body []byte, result protocol.Result, valid func(...bool) bool, reply func(any), reject func(string)) {
	switch op.Name {
	case protocol.EdenScene.Name:
		request := protocol.EdenSceneRequest{EdenPageRequest: protocol.EdenPageRequest{AfterID: -2}}
		if !valid(json.Unmarshal(body, &request) == nil, request.EdenPageRequest.Valid(), slices.Contains(protocol.EdenKinds, request.Kind)) {
			return
		}
		var ids []int
		for id, entity := range e.edges {
			if id > request.AfterID && (request.Kind == "" || entity.kind == request.Kind) {
				ids = append(ids, id)
			}
		}
		slices.Sort(ids)
		reply(e.page(result, request.Limit, ids))
	case protocol.EdenWaypoints.Name:
		request := protocol.EdenWaypointsRequest{GroupID: -1, EdenPageRequest: protocol.EdenPageRequest{AfterID: -2}}
		if !valid(json.Unmarshal(body, &request) == nil, request.EdenPageRequest.Valid(), protocol.ValidEdenID(request.GroupID)) {
			return
		}
		if e.edges[request.GroupID].kind != "group" {
			reject(protocol.UnknownEdenGroup)
			return
		}
		afterIndex := -1
		if request.AfterID != -1 {
			after := e.edges[request.AfterID]
			if after.kind != "waypoint" || after.groupID != request.GroupID {
				reject(protocol.UnknownWaypoint)
				return
			}
			afterIndex = after.index
		}
		var ids []int
		for id, entity := range e.edges {
			if entity.kind == "waypoint" && entity.groupID == request.GroupID && entity.index > afterIndex {
				ids = append(ids, id)
			}
		}
		sort.Slice(ids, func(i, j int) bool { return e.edges[ids[i]].index < e.edges[ids[j]].index })
		reply(e.page(result, request.Limit, ids))
	case protocol.EdenAttributes.Name:
		request := protocol.EdenAttributesRequest{EntityID: -1}
		if !valid(json.Unmarshal(body, &request) == nil, protocol.ValidEdenID(request.EntityID), protocol.ValidEdenAttributeNames(request.Attributes)) {
			return
		}
		answer := protocol.EdenAttributesReply{Result: result, Held: []protocol.EdenHeldAttribute{}}
		if attributes, found := e.Entities[request.EntityID]; found {
			meta := e.edges[request.EntityID]
			answer.Found, answer.Kind = true, meta.kind
			if slices.Contains([]string{"object", "trigger", "logic"}, meta.kind) {
				answer.ClassName = meta.class
			}
			for _, name := range request.Attributes {
				held, known := attributes[name]
				if !known {
					held = protocol.Value{Kind: "nil"}
				}
				answer.Held = append(answer.Held, protocol.EdenHeldAttribute{Attribute: name, Held: held})
			}
		}
		reply(answer)
	case protocol.EdenSetAttributes.Name:
		request := protocol.EdenSetAttributesRequest{EntityID: -1}
		decodeErr := json.Unmarshal(body, &request)
		values := make([]protocol.Value, 0, len(request.Values))
		for _, raw := range request.Values {
			if value, err := protocol.Received(raw); err == nil && value.Kind != "nil" {
				values = append(values, value)
			}
		}
		if !valid(decodeErr == nil, protocol.ValidEdenID(request.EntityID), slices.Contains(protocol.EdenKinds, request.Kind),
			protocol.ValidEdenAttributeNames(request.Attributes), len(values) == len(request.Attributes), len(request.Values) == len(values)) {
			return
		}
		answer := protocol.EdenSetAttributesReply{Result: result, Writes: []protocol.EdenAttributeSet{}}
		if _, found := e.Entities[request.EntityID]; found {
			answer.Found, answer.Kind = true, e.edges[request.EntityID].kind
			if request.Kind != "" && request.Kind != answer.Kind {
				reject(protocol.WrongEdenKind)
				return
			}
			for i, name := range request.Attributes {
				e.write(request.EntityID, name, values[i])
			}
			// Every write happens before any is read back, so a name
			// written twice reports its last value both times.
			for i, name := range request.Attributes {
				held, known := e.Entities[request.EntityID][name]
				if !known {
					held = protocol.Value{Kind: "nil"}
				}
				// The engine reports success for every write, kept or not.
				answer.Writes = append(answer.Writes, protocol.EdenAttributeSet{Attribute: name, Accepted: true, Received: values[i], Held: held})
			}
			// Each attribute change, and the one history step they share.
			e.changeSerial += len(values) + 1
		}
		reply(answer)
	case protocol.EdenConnect.Name:
		request := protocol.EdenConnectRequest{ToID: -1}
		if !valid(json.Unmarshal(body, &request) == nil, request.Valid()) {
			return
		}
		rule, _ := protocol.EdenConnectionRule(request.Connection)
		to, toExists := e.edges[request.ToID]
		answer := protocol.EdenConnectReply{Result: result, ToKind: to.kind, Ends: []protocol.EdenConnectedEnd{}}
		kindsFit := slices.Contains(rule.ToKinds, to.kind)
		for _, id := range request.FromIDs {
			from, exists := e.edges[id]
			toExists = toExists && exists
			kindsFit = kindsFit && slices.Contains(rule.FromKinds, from.kind)
			answer.Ends = append(answer.Ends, protocol.EdenConnectedEnd{EntityID: id, Kind: from.kind,
				ConnectedBefore: e.Linked(rule.Class, id, request.ToID)})
		}
		if !toExists {
			reject(protocol.UnknownEdenEntity)
			return
		}
		if !kindsFit {
			reject(protocol.WrongConnectionKinds)
			return
		}
		for i, id := range request.FromIDs {
			switch {
			case request.Remove:
				e.unlink(func(link edenLink) bool {
					return link.class == rule.Class && ((link.from == id && link.to == request.ToID) || (link.from == request.ToID && link.to == id))
				})
			case !e.Linked(rule.Class, id, request.ToID):
				if rule.Class == "TriggerOwner" {
					// A trigger has one owner: a new one replaces the old.
					e.unlink(func(link edenLink) bool { return link.class == rule.Class && link.to == request.ToID })
				}
				e.links = append(e.links, edenLink{rule.Class, id, request.ToID})
			}
			answer.Ends[i].ConnectedAfter = e.Linked(rule.Class, id, request.ToID)
		}
		e.changeSerial += len(request.FromIDs) + 1
		reply(answer)
	case protocol.EdenRoles.Name:
		request := protocol.EdenRolesRequest{PlayerID: -1}
		if !valid(json.Unmarshal(body, &request) == nil, request.Valid()) {
			return
		}
		named := append(slices.Clone(request.PlayableIDs), request.NotPlayableIDs...)
		if request.PlayerID >= 0 && !slices.Contains(named, request.PlayerID) {
			named = append(named, request.PlayerID)
		}
		for _, id := range named {
			if e.edges[id].class != soldierClass {
				reject(protocol.UnknownEdenUnit)
				return
			}
		}
		answer := protocol.EdenRolesReply{Result: result}
		var moreBefore bool
		answer.RolesBefore, moreBefore = e.roles(named)
		yes, no := protocol.Value{Kind: "b", Bool: true}, protocol.Value{Kind: "b"}
		for _, id := range request.PlayableIDs {
			e.write(id, eden.Playable, yes)
		}
		for _, id := range request.NotPlayableIDs {
			e.write(id, eden.Playable, no)
		}
		if request.PlayerID >= 0 {
			e.write(request.PlayerID, eden.Player, yes)
		}
		if len(named) > 0 {
			e.changeSerial += len(named) + 1
		}
		answer.RolesAfter, answer.More = e.roles(named)
		answer.More = answer.More || moreBefore
		reply(answer)
	case protocol.EdenMissionGet.Name:
		var request protocol.EdenMissionGetRequest
		if !valid(json.Unmarshal(body, &request) == nil, protocol.ValidEdenMissionNames(request.Sections, request.Attributes)) {
			return
		}
		answer := protocol.EdenMissionGetReply{Result: result, Held: []protocol.EdenHeldMissionAttribute{}}
		for i, name := range request.Attributes {
			held, known := e.MissionAttribute(request.Sections[i], name)
			if !known {
				held = protocol.Value{Kind: "nil"}
			}
			answer.Held = append(answer.Held, protocol.EdenHeldMissionAttribute{Section: request.Sections[i], Attribute: name, Held: held})
		}
		reply(answer)
	case protocol.EdenMissionSet.Name:
		var request protocol.EdenMissionSetRequest
		decodeErr := json.Unmarshal(body, &request)
		values := make([]protocol.Value, 0, len(request.Values))
		for _, raw := range request.Values {
			if value, err := protocol.Received(raw); err == nil && value.Kind != "nil" {
				values = append(values, value)
			}
		}
		if !valid(decodeErr == nil, protocol.ValidEdenMissionNames(request.Sections, request.Attributes),
			len(values) == len(request.Attributes), len(request.Values) == len(values)) {
			return
		}
		// The engine ignores a name it does not know, and counts it as a
		// change all the same.
		for i, name := range request.Attributes {
			e.setMissionAttribute(request.Sections[i], name, values[i])
		}
		answer := protocol.EdenMissionSetReply{Result: result, Writes: []protocol.EdenMissionAttributeSet{}}
		for i, name := range request.Attributes {
			held, known := e.MissionAttribute(request.Sections[i], name)
			if !known {
				held = protocol.Value{Kind: "nil"}
			}
			answer.Writes = append(answer.Writes, protocol.EdenMissionAttributeSet{Section: request.Sections[i], Attribute: name, Received: values[i], Held: held})
		}
		e.changeSerial += len(values) + 1
		reply(answer)
	case protocol.EdenConnections.Name:
		request := protocol.EdenConnectionsRequest{EntityID: -1}
		if !valid(json.Unmarshal(body, &request) == nil, protocol.ValidEdenID(request.EntityID)) {
			return
		}
		meta, found := e.edges[request.EntityID]
		answer := protocol.EdenConnectionsReply{Result: result, Found: found, Kind: meta.kind, Connections: []protocol.EdenConnectionRow{}}
		for _, link := range e.links {
			other := link.to
			if link.to == request.EntityID {
				other = link.from
			} else if link.from != request.EntityID {
				continue
			}
			if len(answer.Connections) == protocol.MaxEdenConnections {
				answer.More = true
				break
			}
			answer.Connections = append(answer.Connections, protocol.EdenConnectionRow{Connection: link.class, EntityID: other, Kind: e.edges[other].kind})
		}
		reply(answer)
	case protocol.EdenPlace.Name:
		var request protocol.EdenPlaceRequest
		decodeErr := json.Unmarshal(body, &request)
		position, posErr := protocol.EdenPosition(request.PositionATLM)
		if !valid(decodeErr == nil, posErr == nil, request.ClassName != "", slices.Contains(protocol.EdenPlaceKinds, request.Kind),
			!request.Crewed || request.Kind == "object") {
			return
		}
		kind := map[string]string{"B_Soldier_F": "object", "Land_HelipadEmpty_F": "object", "C_Offroad_01_F": "object",
			"EmptyDetector": "trigger", "Logic": "logic", "Zed_Module": "logic", "mil_dot": "marker"}[request.ClassName]
		if kind != request.Kind {
			reject(protocol.UnknownEdenClass)
			return
		}
		before, groupID := e.counts(), -1
		if request.ClassName == "B_Soldier_F" {
			groupID = e.add("group", "", -1, -1, protocol.Value{Kind: "nil"})
		}
		// A crewed car's driver comes in a group made before the car.
		crewed := request.Crewed && request.ClassName == "C_Offroad_01_F"
		crewGroupID := -1
		if crewed {
			crewGroupID = e.add("group", "", -1, -1, protocol.Value{Kind: "nil"})
		}
		id := e.add(kind, request.ClassName, groupID, -1, e.placePosition(position))
		crew := []protocol.EdenEntity{}
		if crewed {
			driverID := e.add("object", "C_man_1", crewGroupID, -1, e.Entities[id]["position"])
			driver := e.edges[driverID]
			driver.vehicleID = id
			e.edges[driverID] = driver
			crew = append(crew, e.row(driverID))
		}
		e.changeSerial++
		reply(protocol.EdenCreateReply{Result: result, CreatedID: id, Entities: []protocol.EdenEntity{e.row(id)}, Crew: crew,
			EdenCounts: protocol.EdenCounts{CountsBefore: before, CountsAfter: e.counts()}})
	case protocol.EdenAddWaypoint.Name:
		request := protocol.EdenAddWaypointRequest{GroupID: -1}
		decodeErr := json.Unmarshal(body, &request)
		position, posErr := protocol.EdenPosition(request.PositionATLM)
		if !valid(decodeErr == nil, posErr == nil, request.ClassName != "", protocol.ValidEdenID(request.GroupID)) {
			return
		}
		if e.edges[request.GroupID].kind != "group" {
			reject(protocol.UnknownEdenGroup)
			return
		}
		// The game finds a class whatever its case and reports the
		// config's spelling of it.
		className := "Move"
		if !strings.EqualFold(request.ClassName, className) {
			reject(protocol.UnknownEdenClass)
			return
		}
		before, index := e.counts(), 0
		for _, entity := range e.edges {
			if entity.kind == "waypoint" && entity.groupID == request.GroupID {
				index = max(index, entity.index+1)
			}
		}
		id := e.add("waypoint", className, request.GroupID, index, e.placePosition(position))
		e.changeSerial += 2
		reply(protocol.EdenCreateReply{Result: result, CreatedID: id, Entities: []protocol.EdenEntity{e.row(id)}, Crew: []protocol.EdenEntity{},
			EdenCounts: protocol.EdenCounts{CountsBefore: before, CountsAfter: e.counts()}})
	case protocol.EdenDelete.Name:
		request := protocol.EdenDeleteRequest{EntityID: -1}
		if !valid(json.Unmarshal(body, &request) == nil, protocol.ValidEdenID(request.EntityID)) {
			return
		}
		meta, found := e.edges[request.EntityID]
		before := e.counts()
		var sources []int
		if found {
			if meta.kind == "group" {
				sources = append(sources, request.EntityID)
			} else if meta.groupID >= 0 {
				sources = append(sources, meta.groupID)
			}
			entities, edges := maps.Clone(e.Entities), maps.Clone(e.edges)
			e.undoDelete = func() {
				e.Entities, e.edges = entities, edges
				e.undoDelete = nil
			}
			e.delete(request.EntityID)
			e.changeSerial++
		}
		_, stillExists := e.edges[request.EntityID]
		reply(protocol.EdenDeleteReply{Result: result, FoundBefore: found, FoundAfter: stillExists, Kind: meta.kind,
			SourceGroup: e.groupRefs(sources), EdenCounts: protocol.EdenCounts{CountsBefore: before, CountsAfter: e.counts()}})
	case protocol.EdenGroup.Name:
		request := protocol.EdenGroupRequest{GroupID: -1}
		if !valid(json.Unmarshal(body, &request) == nil, protocol.ValidEdenID(request.GroupID), protocol.ValidEdenIDs(request.UnitIDs)) {
			return
		}
		if e.edges[request.GroupID].kind != "group" {
			reject(protocol.UnknownEdenGroup)
			return
		}
		for _, id := range request.UnitIDs {
			if e.edges[id].class != soldierClass {
				reject(protocol.UnknownEdenUnit)
				return
			}
		}
		before := e.counts()
		var sources []int
		units := make([]protocol.EdenMembership, 0, len(request.UnitIDs))
		for _, id := range request.UnitIDs {
			unit := e.edges[id]
			if unit.groupID >= 0 && unit.groupID != request.GroupID && !slices.Contains(sources, unit.groupID) {
				sources = append(sources, unit.groupID)
			}
			unit.groupID = request.GroupID
			e.edges[id] = unit
			units = append(units, protocol.EdenMembership{EntityID: id, GroupID: e.edges[id].groupID, Found: true})
		}
		for _, id := range sources {
			e.deleteEmptyGroup(id)
		}
		e.changeSerial += 3
		reply(protocol.EdenGroupReply{Result: result, Units: units, SourceGroup: e.groupRefs(sources),
			EdenCounts: protocol.EdenCounts{CountsBefore: before, CountsAfter: e.counts()}})
	}
}

func (e *Editor) placePosition(position protocol.Value) protocol.Value {
	if e.PlacePosition != nil {
		return e.PlacePosition(position)
	}
	return position
}
