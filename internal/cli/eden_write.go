package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"

	"github.com/amterp/agentic-arma/internal/bridge/drive"
	"github.com/amterp/agentic-arma/internal/bridge/protocol"
	"github.com/amterp/agentic-arma/internal/eden"
	"github.com/amterp/ra"
)

type createEdenCommand struct {
	bridgeFlags
	workspaceFlags
	used      *bool
	kind      *string
	groupID   *int
	className *string
	positionM *string
	crewed    *bool
}

func registerEdenCreate(root *ra.Cmd, stdout io.Writer, waypoint bool) createEdenCommand {
	var command createEdenCommand
	cmdName, description := "place", "Place an entity in Eden and report its measured position."
	if waypoint {
		cmdName, description = "add", "Append a waypoint and report what Eden holds."
	}
	cmd := newCommand(cmdName, description, stdout)
	command.used = must(root.RegisterCmd(cmd))
	if waypoint {
		command.groupID = registerEdenID(cmd, "group-id", "The destination group's Eden ID.")
	} else {
		command.kind = must(ra.NewString("kind").SetFlagOnly(true).SetDefault("object").
			SetEnumConstraint(protocol.EdenPlaceKinds).SetUsage("Eden entity kind.").Register(cmd))
		command.crewed = must(ra.NewBool("crewed").SetFlagOnly(true).
			SetUsage("Place a vehicle with the crew its class defines, seated. Each crew member is an Eden entity of its own, listed under crew.").Register(cmd))
	}
	classFlag, classUsage := "class", "The class name registered in the game."
	if waypoint {
		classFlag = "type"
		classUsage = "The waypoint type as its class in the classes dump, such as MOVE or TransportUnload. The engine refuses the script name `find` shows, such as TR UNLOAD."
		cmdName = "waypoint add"
	}
	command.className = must(ra.NewString(classFlag).SetUsage(classUsage).Register(cmd))
	command.positionM = must(ra.NewString("position-atl-m").
		SetUsage("JSON triple [east,north,height above terrain], in meters.").Register(cmd))
	command.bridgeFlags = registerBridgeFlags(cmd, cmdName, "10s")
	command.workspaceFlags = registerWorkspaceFlags(cmd)
	return command
}

type edenCreateAsked struct {
	Kind         string          `json:"kind"`
	ClassName    string          `json:"class_name"`
	PositionATLM json.RawMessage `json:"position_atl_m"`
	GroupID      *int            `json:"group_id,omitempty"`
	Crewed       bool            `json:"crewed,omitempty"`
}

type edenWriteEvidence struct {
	Outcome                 string `json:"outcome"`
	Match                   bool   `json:"match"`
	OtherEntityCountChanges bool   `json:"other_entity_count_changes"`
	protocol.EdenCounts
}

// writeEvidence reports whether any kind's count moved by other than what
// the write was expected to bring, kind by kind.
func writeEvidence(counts protocol.EdenCounts, known, match bool, expected map[string]int) edenWriteEvidence {
	evidence := edenWriteEvidence{EdenCounts: counts, Outcome: "measured", Match: match}
	for _, name := range protocol.EdenKinds {
		if name == "" {
			continue
		}
		before, hasBefore := counts.CountsBefore[name]
		after, hasAfter := counts.CountsAfter[name]
		if !hasBefore || !hasAfter || before < 0 || after < 0 {
			known = false
		}
		evidence.OtherEntityCountChanges = evidence.OtherEntityCountChanges || after-before != expected[name]
	}
	if !known {
		evidence.Outcome, evidence.Match = "indeterminate", false
	}
	return evidence
}

func finishEdenWrite(stdout, stderr io.Writer, name string, output any, evidence edenWriteEvidence) int {
	if !printJSON(stdout, stderr, name, output) {
		return exitIndeterminate
	}
	if evidence.Outcome == "indeterminate" {
		return exitIndeterminate
	}
	if !evidence.Match {
		return exitFailed
	}
	return 0
}

// sendEdenWrite sends one write to Eden. With a workspace named, the write
// carries that workspace's mission and load, so the addon refuses it if Eden
// has opened anything else by the time it arrives.
func sendEdenWrite[Request, Reply any](ctx context.Context, deps Dependencies, flags workspaceFlags, d drive.Driver,
	op protocol.Operation, build func(protocol.Action) Request) (Reply, error) {
	var none Reply
	status, err := d.Status(ctx)
	if err != nil {
		return none, err
	}
	if *flags.workspace != "" {
		mission, guarded, err := flags.hold(ctx, deps, d, status, false, op)
		if err != nil {
			return none, err
		}
		defer mission.Close()
		d = guarded
	}
	return drive.Send[Request, Reply](ctx, d, status, op, build)
}

func (c createEdenCommand) run(ctx context.Context, stdout, stderr io.Writer, deps Dependencies) int {
	asked := edenCreateAsked{ClassName: *c.className, PositionATLM: json.RawMessage(*c.positionM), GroupID: c.groupID}
	expected, err := protocol.EdenPosition(asked.PositionATLM)
	if err != nil {
		return c.badInput(stderr, err.Error())
	}
	if strings.TrimSpace(asked.ClassName) == "" {
		return c.badInput(stderr, "the class name is empty")
	}
	d, ok := c.driver(stderr, deps)
	if !ok {
		return exitUsage
	}
	var reply protocol.EdenCreateReply
	if c.groupID == nil {
		asked.Kind, asked.Crewed = *c.kind, *c.crewed
		if asked.Crewed && asked.Kind != "object" {
			return c.badInput(stderr, "--crewed applies to objects")
		}
		reply, err = sendEdenWrite[protocol.EdenPlaceRequest, protocol.EdenCreateReply](ctx, deps, c.workspaceFlags, d, protocol.EdenPlace,
			func(action protocol.Action) protocol.EdenPlaceRequest {
				return protocol.EdenPlaceRequest{Action: action, Kind: asked.Kind, ClassName: asked.ClassName, PositionATLM: asked.PositionATLM,
					Crewed: asked.Crewed}
			})
	} else {
		asked.Kind = "waypoint"
		reply, err = sendEdenWrite[protocol.EdenAddWaypointRequest, protocol.EdenCreateReply](ctx, deps, c.workspaceFlags, d, protocol.EdenAddWaypoint,
			func(action protocol.Action) protocol.EdenAddWaypointRequest {
				return protocol.EdenAddWaypointRequest{Action: action, GroupID: *c.groupID, ClassName: asked.ClassName,
					PositionATLM: asked.PositionATLM}
			})
	}
	if err != nil {
		code := c.fail(stdout, stderr, err)
		var rejected *drive.Rejected
		if errors.As(err, &rejected) && rejected.Message == protocol.UnknownEdenClass {
			if hint := unknownClassHint(ctx, deps, asked.Kind, asked.ClassName); hint != "" {
				fmt.Fprintf(stderr, "%s %s: %s\n", name, c.name, hint)
			}
		}
		return code
	}
	output := struct {
		edenWriteEvidence
		Asked          edenCreateAsked `json:"asked"`
		CreatedID      *int            `json:"created_id"`
		Held           *edenEntity     `json:"held"`
		PositionDeltaM *[3]float64     `json:"position_delta_m,omitempty"`
		Crew           []edenEntity    `json:"crew,omitempty"`
		Notes          []string        `json:"notes,omitempty"`
	}{Asked: asked}
	if protocol.ValidEdenID(reply.CreatedID) {
		output.CreatedID = &reply.CreatedID
	}
	known, match := false, false
	if len(reply.Entities) == 1 && output.CreatedID != nil && reply.Entities[0].EntityID == *output.CreatedID {
		row := reply.Entities[0]
		held := displayEdenEntity(row)
		output.Held = &held
		known = row.ClassName != "" && row.PositionATLM.Kind == "a"
		if known {
			match = row.Kind == asked.Kind && strings.EqualFold(row.ClassName, asked.ClassName) &&
				eden.SamePosition(expected, row.PositionATLM) && (c.groupID == nil || row.GroupID == *c.groupID)
			if match && !row.PositionATLM.Equal(expected) {
				output.Notes = append(output.Notes, heightStepNote)
			}
			output.PositionDeltaM = &[3]float64{
				edenAxisM(row.PositionATLM, 0) - edenAxisM(expected, 0),
				edenAxisM(row.PositionATLM, 1) - edenAxisM(expected, 1),
				edenAxisM(row.PositionATLM, 2) - edenAxisM(expected, 2),
			}
		}
	}
	brought := map[string]int{}
	if output.CreatedID != nil {
		brought[asked.Kind] = 1
	}
	// A unit placed alone brings a group of its own; a vehicle brings none.
	if c.groupID == nil && output.Held != nil && protocol.ValidEdenID(reply.Entities[0].GroupID) &&
		reply.CountsAfter["group"]-reply.CountsBefore["group"] == 1 {
		brought["group"] = 1
	}
	if asked.Crewed {
		// The engine may report the crew's group as the vehicle's own, so
		// the groups are counted once across the vehicle and its crew.
		groups := map[int]bool{}
		if output.Held != nil && protocol.ValidEdenID(reply.Entities[0].GroupID) {
			groups[reply.Entities[0].GroupID] = true
		}
		for _, member := range reply.Crew {
			output.Crew = append(output.Crew, displayEdenEntity(member))
			if protocol.ValidEdenID(member.GroupID) {
				groups[member.GroupID] = true
			}
		}
		brought["object"] += len(reply.Crew)
		if len(reply.Crew) > 0 {
			brought["group"] = len(groups)
		}
		if len(reply.Crew) == 0 {
			match = false
			output.Notes = append(output.Notes, "The class brought no crew: it has no crew of its own, or it is not a vehicle. The entity was placed.")
		}
	}
	output.edenWriteEvidence = writeEvidence(reply.EdenCounts, known, match, brought)
	return finishEdenWrite(stdout, stderr, c.name, output, output.edenWriteEvidence)
}

func edenAxisM(position protocol.Value, axis int) float64 {
	n, _ := strconv.ParseFloat(position.Items[axis].Text, 32)
	return n
}

type deleteCommand struct {
	bridgeFlags
	workspaceFlags
	used     *bool
	entityID *int
}

func registerDelete(root *ra.Cmd, stdout io.Writer) deleteCommand {
	cmd := newCommand("delete", "Delete an Eden entity and check whether its ID still resolves.", stdout)
	return deleteCommand{
		used:        must(root.RegisterCmd(cmd)),
		entityID:    registerEdenID(cmd, "entity-id", "The Eden ID to delete. A group deletion may remove its members and route."),
		bridgeFlags: registerBridgeFlags(cmd, "delete", "10s"), workspaceFlags: registerWorkspaceFlags(cmd),
	}
}

type edenGroupRef struct {
	GroupID int  `json:"group_id"`
	Found   bool `json:"found"`
}

func displayEdenGroups(groups []protocol.EdenGroupRef) []edenGroupRef {
	output := make([]edenGroupRef, 0, len(groups))
	for _, group := range groups {
		output = append(output, edenGroupRef{GroupID: group.GroupID, Found: group.Found})
	}
	return output
}

func (c deleteCommand) run(ctx context.Context, stdout, stderr io.Writer, deps Dependencies) int {
	d, ok := c.driver(stderr, deps)
	if !ok {
		return exitUsage
	}
	reply, err := sendEdenWrite[protocol.EdenDeleteRequest, protocol.EdenDeleteReply](ctx, deps, c.workspaceFlags, d, protocol.EdenDelete,
		func(action protocol.Action) protocol.EdenDeleteRequest {
			return protocol.EdenDeleteRequest{Action: action, EntityID: *c.entityID}
		})
	if err != nil {
		return c.fail(stdout, stderr, err)
	}
	match := reply.FoundBefore && !reply.FoundAfter
	expectedDelta := 0
	if match {
		expectedDelta = -1
	}
	known := reply.SourceGroup != nil && (reply.FoundBefore == (reply.Kind != "")) &&
		slices.Contains(protocol.EdenKinds, reply.Kind)
	evidence := writeEvidence(reply.EdenCounts, known, match, map[string]int{reply.Kind: expectedDelta})
	output := struct {
		edenWriteEvidence
		EntityID     int            `json:"entity_id"`
		Kind         string         `json:"kind,omitempty"`
		FoundBefore  bool           `json:"found_before"`
		FoundAfter   bool           `json:"found_after"`
		SourceGroups []edenGroupRef `json:"source_groups"`
	}{evidence, *c.entityID, reply.Kind, reply.FoundBefore, reply.FoundAfter, displayEdenGroups(reply.SourceGroup)}
	return finishEdenWrite(stdout, stderr, c.name, output, evidence)
}

type groupCommand struct {
	bridgeFlags
	workspaceFlags
	used    *bool
	groupID *int
	unitIDs *[]int
}

func registerGroup(root *ra.Cmd, stdout io.Writer) groupCommand {
	cmd := newCommand("group", "Join units to an Eden group and read back their membership.", stdout)
	return groupCommand{
		used:    must(root.RegisterCmd(cmd)),
		groupID: registerEdenID(cmd, "group-id", "The destination group's Eden ID."),
		unitIDs: must(ra.NewIntSlice("unit-id").SetMin(0, true).SetMax(protocol.MaxEdenID, true).SetVariadic(true).
			SetUsage("One or more distinct unit Eden IDs.").Register(cmd)),
		bridgeFlags: registerBridgeFlags(cmd, "group", "10s"), workspaceFlags: registerWorkspaceFlags(cmd),
	}
}

func (c groupCommand) run(ctx context.Context, stdout, stderr io.Writer, deps Dependencies) int {
	if !protocol.ValidEdenIDs(*c.unitIDs) {
		return c.badInput(stderr, fmt.Sprintf("give between 1 and %d distinct unit IDs", protocol.MaxEdenGroupUnits))
	}
	d, ok := c.driver(stderr, deps)
	if !ok {
		return exitUsage
	}
	reply, err := sendEdenWrite[protocol.EdenGroupRequest, protocol.EdenGroupReply](ctx, deps, c.workspaceFlags, d, protocol.EdenGroup,
		func(action protocol.Action) protocol.EdenGroupRequest {
			return protocol.EdenGroupRequest{Action: action, GroupID: *c.groupID, UnitIDs: *c.unitIDs}
		})
	if err != nil {
		return c.fail(stdout, stderr, err)
	}
	type membership struct {
		EntityID int  `json:"entity_id"`
		GroupID  *int `json:"group_id"`
		Found    bool `json:"found"`
	}
	units := make([]membership, 0, len(reply.Units))
	known, match := len(reply.Units) == len(*c.unitIDs) && reply.SourceGroup != nil, true
	for i, unit := range reply.Units {
		known = known && unit.EntityID == (*c.unitIDs)[i]
		member := membership{EntityID: unit.EntityID, Found: unit.Found}
		if unit.GroupID >= 0 {
			member.GroupID = &unit.GroupID
		}
		units = append(units, member)
		match = match && unit.Found && unit.GroupID == *c.groupID
	}
	evidence := writeEvidence(reply.EdenCounts, known, match, nil)
	output := struct {
		edenWriteEvidence
		GroupID      int            `json:"group_id"`
		UnitIDs      []int          `json:"unit_ids"`
		Held         []membership   `json:"held"`
		SourceGroups []edenGroupRef `json:"source_groups"`
	}{evidence, *c.groupID, *c.unitIDs, units, displayEdenGroups(reply.SourceGroup)}
	return finishEdenWrite(stdout, stderr, c.name, output, evidence)
}
