package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/amterp/agentic-arma/internal/bridge/client"
	"github.com/amterp/agentic-arma/internal/bridge/drive"
	"github.com/amterp/agentic-arma/internal/bridge/protocol"
	"github.com/amterp/ra"
)

const edenPageOutputBytes = 16 * 1024

type edenPageFlags struct {
	afterID *int
	limit   *int
}

func registerEdenPageFlags(cmd *ra.Cmd) edenPageFlags {
	return edenPageFlags{
		afterID: must(ra.NewInt("after-id").SetFlagOnly(true).SetDefault(-1).SetMin(-1, true).
			SetMax(protocol.MaxEdenID, true).SetUsage("Resume after the Eden ID from the previous page.").Register(cmd)),
		limit: must(ra.NewInt("limit").SetFlagOnly(true).SetDefault(16).SetMin(1, true).
			SetMax(protocol.MaxEdenPage, true).SetUsage("Maximum entities to return.").Register(cmd)),
	}
}

type sceneCommand struct {
	bridgeFlags
	edenPageFlags
	used    *bool
	kind    *string
	layerID *int
	name    *string
	areaM   *string
}

func registerScene(root *ra.Cmd, stdout io.Writer) sceneCommand {
	cmd := newCommand("scene", "Read a filtered page of Eden entities.", stdout)
	return sceneCommand{
		used: must(root.RegisterCmd(cmd)),
		kind: must(ra.NewString("kind").SetFlagOnly(true).SetOptional(true).
			SetUsage("Filter by kind (object, group, trigger, logic, waypoint, marker or comment).").Register(cmd)),
		layerID: must(ra.NewInt("layer-id").SetFlagOnly(true).SetDefault(-2).SetMin(-2, true).
			SetMax(protocol.MaxEdenID, true).SetUsage("Filter by direct Eden layer ID (-1 selects the root).").Register(cmd)),
		name: must(ra.NewString("name").SetFlagOnly(true).SetOptional(true).
			SetUsage("Filter by a case-insensitive substring of the entity name.").Register(cmd)),
		areaM: must(ra.NewString("area-m").SetFlagOnly(true).SetOptional(true).
			SetUsage("Filter by the inclusive rectangle [west,south,east,north] in meters.").Register(cmd)),
		edenPageFlags: registerEdenPageFlags(cmd),
		bridgeFlags:   registerBridgeFlags(cmd, "scene", "10s"),
	}
}

type edenEntity struct {
	EntityID     int    `json:"entity_id"`
	Kind         string `json:"kind"`
	LayerID      int    `json:"layer_id"`
	Name         string `json:"name"`
	ClassName    string `json:"class_name,omitempty"`
	PositionATLM any    `json:"position_atl_m"`
	GroupID      *int   `json:"group_id,omitempty"`
	Index        *int   `json:"index,omitempty"`
}

func displayEdenEntity(row protocol.EdenEntity) edenEntity {
	entity := edenEntity{
		EntityID: row.EntityID, Kind: row.Kind, LayerID: row.LayerID, Name: row.Name,
		ClassName: row.ClassName, PositionATLM: row.PositionATLM.Display(),
	}
	if row.GroupID >= 0 {
		entity.GroupID = &row.GroupID
	}
	if row.Index >= 0 {
		entity.Index = &row.Index
	}
	return entity
}

type edenPage struct {
	Entities    []edenEntity `json:"entities"`
	NextAfterID *int         `json:"next_after_id"`
	Partial     bool         `json:"partial,omitempty"`
}

func (p *edenPage) append(row protocol.EdenEntity) bool {
	p.Entities = append(p.Entities, displayEdenEntity(row))
	data, err := json.Marshal(p)
	if err != nil || len(data) > edenPageOutputBytes-64 {
		p.Entities = p.Entities[:len(p.Entities)-1]
		return false
	}
	return true
}

func (c sceneCommand) run(ctx context.Context, stdout, stderr io.Writer, deps Dependencies) int {
	var area []*float32
	if *c.areaM != "" {
		if err := json.Unmarshal([]byte(*c.areaM), &area); err != nil || len(area) != 4 ||
			slices.Contains(area, nil) || *area[0] > *area[2] || *area[1] > *area[3] {
			return c.badInput(stderr, "area must be [west,south,east,north] with ordered finite coordinates")
		}
	}
	if !slices.Contains(protocol.EdenKinds, *c.kind) {
		return c.badInput(stderr, "unknown entity kind")
	}
	d, ok := c.driver(stderr, deps)
	if !ok {
		return exitUsage
	}
	status, err := d.Status(ctx)
	if err != nil {
		return c.fail(stdout, stderr, err)
	}
	needle := strings.ToLower(*c.name)
	match := func(row protocol.EdenEntity) bool {
		if (*c.layerID != -2 && row.LayerID != *c.layerID) || !strings.Contains(strings.ToLower(row.Name), needle) {
			return false
		}
		if area == nil {
			return true
		}
		if row.PositionATLM.Kind == "nil" {
			return false
		}
		x, y := edenAxisM(row.PositionATLM, 0), edenAxisM(row.PositionATLM, 1)
		return float32(x) >= *area[0] && float32(x) <= *area[2] && float32(y) >= *area[1] && float32(y) <= *area[3]
	}
	afterID := *c.afterID
	page := edenPage{Entities: []edenEntity{}}
	for {
		if afterID != *c.afterID && d.Deadline.Sub(d.Now()) < client.MinExecTimeout {
			page.NextAfterID, page.Partial = &afterID, true
			break
		}
		batch, err := drive.Send[protocol.EdenSceneRequest, protocol.EdenPageReply](ctx, d, status, protocol.EdenScene,
			func(action protocol.Action) protocol.EdenSceneRequest {
				return protocol.EdenSceneRequest{Action: action, Kind: *c.kind,
					EdenPageRequest: protocol.EdenPageRequest{AfterID: afterID, Limit: protocol.MaxEdenPage}}
			})
		if err != nil {
			if afterID != *c.afterID && errors.Is(err, context.DeadlineExceeded) {
				page.NextAfterID, page.Partial = &afterID, true
				break
			}
			return c.fail(stdout, stderr, err)
		}
		if err := checkEdenPage(batch, protocol.MaxEdenPage); err != nil {
			return c.fail(stdout, stderr, err)
		}
		for _, row := range batch.Entities {
			if row.EntityID <= afterID || (*c.kind != "" && row.Kind != *c.kind) {
				return c.fail(stdout, stderr, errors.New("the scene returned an entity outside the requested ID range or kind"))
			}
			if match(row) && !page.append(row) {
				if len(page.Entities) == 0 {
					return c.fail(stdout, stderr, fmt.Errorf("entity %d exceeds the page output limit", row.EntityID))
				}
				page.NextAfterID = &afterID
				return c.printPage(stdout, stderr, page)
			}
			afterID = row.EntityID
			if len(page.Entities) == *c.limit {
				if batch.More || row.EntityID != batch.Entities[len(batch.Entities)-1].EntityID {
					page.NextAfterID = &afterID
				}
				return c.printPage(stdout, stderr, page)
			}
		}
		if !batch.More {
			break
		}
	}
	return c.printPage(stdout, stderr, page)
}

func checkEdenPage(reply protocol.EdenPageReply, limit int) error {
	if reply.Entities == nil || len(reply.Entities) > limit || (reply.More && len(reply.Entities) == 0) {
		return errors.New("the game returned an invalid Eden page")
	}
	return nil
}

func (flags bridgeFlags) printPage(stdout, stderr io.Writer, page edenPage) int {
	if !printJSON(stdout, stderr, flags.name, page) {
		return exitIncomplete
	}
	return 0
}

func (flags bridgeFlags) badInput(stderr io.Writer, reason string) int {
	fmt.Fprintf(stderr, "%s %s: %s. Nothing was sent\n", name, flags.name, reason)
	return exitUsage
}

type waypointCommand struct {
	used *bool
	add  createEdenCommand
	list waypointListCommand
}

type waypointListCommand struct {
	bridgeFlags
	edenPageFlags
	used    *bool
	groupID *int
}

func registerWaypoint(root *ra.Cmd, stdout io.Writer) waypointCommand {
	cmd := newCommand("waypoint", "Add or read a group's waypoints in Eden.", stdout)
	list := newCommand("list", "Read a page of a group's route in waypoint order.", stdout)
	return waypointCommand{
		used: must(root.RegisterCmd(cmd)),
		add:  registerEdenCreate(cmd, stdout, true),
		list: waypointListCommand{
			used:          must(cmd.RegisterCmd(list)),
			groupID:       registerEdenID(list, "group-id", "The group's Eden ID."),
			bridgeFlags:   registerBridgeFlags(list, "waypoint list", "10s"),
			edenPageFlags: registerEdenPageFlags(list),
		},
	}
}

func (c waypointCommand) run(ctx context.Context, stdout, stderr io.Writer, deps Dependencies) int {
	if *c.add.used {
		return c.add.run(ctx, stdout, stderr, deps)
	}
	if *c.list.used {
		return c.list.run(ctx, stdout, stderr, deps)
	}
	return exitUsage
}

func (c waypointListCommand) run(ctx context.Context, stdout, stderr io.Writer, deps Dependencies) int {
	d, ok := c.driver(stderr, deps)
	if !ok {
		return exitUsage
	}
	status, err := d.Status(ctx)
	if err != nil {
		return c.fail(stdout, stderr, err)
	}
	batch, err := drive.Send[protocol.EdenWaypointsRequest, protocol.EdenPageReply](ctx, d, status, protocol.EdenWaypoints,
		func(action protocol.Action) protocol.EdenWaypointsRequest {
			return protocol.EdenWaypointsRequest{Action: action, GroupID: *c.groupID,
				EdenPageRequest: protocol.EdenPageRequest{AfterID: *c.afterID, Limit: *c.limit}}
		})
	if err != nil {
		return c.fail(stdout, stderr, err)
	}
	if err := checkEdenPage(batch, *c.limit); err != nil {
		return c.fail(stdout, stderr, err)
	}
	page := edenPage{Entities: []edenEntity{}}
	afterID, index := *c.afterID, -1
	for i, row := range batch.Entities {
		if row.Kind != "waypoint" || row.GroupID != *c.groupID || row.Index <= index || row.EntityID == *c.afterID {
			return c.fail(stdout, stderr, errors.New("the game returned a waypoint outside the requested route or order"))
		}
		if !page.append(row) {
			if i == 0 {
				return c.fail(stdout, stderr, fmt.Errorf("waypoint %d exceeds the page output limit", row.EntityID))
			}
			batch.More = true
			break
		}
		afterID, index = row.EntityID, row.Index
	}
	if batch.More {
		page.NextAfterID = &afterID
	}
	return c.printPage(stdout, stderr, page)
}

func registerEdenID(cmd *ra.Cmd, flag, usage string) *int {
	return must(ra.NewInt(flag).SetMin(0, true).SetMax(protocol.MaxEdenID, true).SetUsage(usage).Register(cmd))
}
