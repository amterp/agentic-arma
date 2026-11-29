package bridgetest

import (
	"encoding/json"
	"maps"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/amterp/agentic-arma/internal/bridge/protocol"
)

type edenEntity struct {
	kind, class    string
	groupID, index int
	layerID        int
}

func (e *Editor) add(kind, class string, groupID, index int, position protocol.Value) int {
	id := e.nextID
	e.nextID++
	e.edges[id] = edenEntity{kind: kind, class: class, groupID: groupID, index: index, layerID: -1}
	e.Entities[id] = map[string]protocol.Value{"position": position, "name": {Kind: "s"}}
	return id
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
	nextID   int
}

// Scene copies what the editor holds, for a test's stand-in mission file.
func (e *Editor) Scene() Scene {
	scene := Scene{entities: make(map[int]map[string]protocol.Value), edges: maps.Clone(e.edges), nextID: e.nextID}
	for id, attributes := range e.Entities {
		scene.entities[id] = maps.Clone(attributes)
	}
	return scene
}

// SetScene replaces what the editor holds, as loading a mission file does.
func (e *Editor) SetScene(scene Scene) {
	// Copied again, so that one saved scene can be loaded more than once.
	loaded := (&Editor{Entities: scene.entities, edges: scene.edges, nextID: scene.nextID}).Scene()
	e.Entities, e.edges, e.nextID, e.undoDelete = loaded.entities, loaded.edges, loaded.nextID, nil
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
	case protocol.EdenPlace.Name:
		var request protocol.EdenPlaceRequest
		decodeErr := json.Unmarshal(body, &request)
		position, posErr := protocol.EdenPosition(request.PositionATLM)
		if !valid(decodeErr == nil, posErr == nil, request.ClassName != "", slices.Contains(protocol.EdenPlaceKinds, request.Kind)) {
			return
		}
		kind := map[string]string{"B_Soldier_F": "object", "Land_HelipadEmpty_F": "object", "C_Offroad_01_F": "object",
			"EmptyDetector": "trigger", "Logic": "logic", "mil_dot": "marker"}[request.ClassName]
		if kind != request.Kind {
			reject(protocol.UnknownEdenClass)
			return
		}
		before, groupID := e.counts(), -1
		if request.ClassName == "B_Soldier_F" {
			groupID = e.add("group", "", -1, -1, protocol.Value{Kind: "nil"})
		}
		id := e.add(kind, request.ClassName, groupID, -1, e.placePosition(position))
		e.changeSerial++
		reply(protocol.EdenCreateReply{Result: result, CreatedID: id, Entities: []protocol.EdenEntity{e.row(id)},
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
		reply(protocol.EdenCreateReply{Result: result, CreatedID: id, Entities: []protocol.EdenEntity{e.row(id)},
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
			if e.edges[id].class != "B_Soldier_F" {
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
