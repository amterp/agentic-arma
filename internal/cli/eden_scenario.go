package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/amterp/agentic-arma/internal/bridge/client"
	"github.com/amterp/agentic-arma/internal/bridge/drive"
	"github.com/amterp/agentic-arma/internal/bridge/protocol"
	"github.com/amterp/agentic-arma/internal/check"
	"github.com/amterp/agentic-arma/internal/eden"
	"github.com/amterp/ra"
)

// attributeWrite is one attribute a command sets, with the flag that asked.
type attributeWrite struct {
	Flag      string
	Attribute string
	Value     any
}

// writtenAttribute reports one write in the words edit uses.
type writtenAttribute struct {
	Flag      string          `json:"flag,omitempty"`
	Attribute string          `json:"attribute"`
	Asked     json.RawMessage `json:"asked"`
	Received  any             `json:"received"`
	Held      any             `json:"held"`
	Accepted  bool            `json:"accepted"`
	Match     bool            `json:"match"`
}

// setAttributes sends writes as one request and reports each as the engine
// received and holds it. ok is false when the entity was missing or a held
// value differs from the one received.
func setAttributes(ctx context.Context, d drive.Driver, status client.Status, entityID int, kind string,
	writes []attributeWrite) (protocol.EdenSetAttributesReply, []writtenAttribute, bool, error) {
	names := make([]string, len(writes))
	values := make([]json.RawMessage, len(writes))
	for i, write := range writes {
		raw, err := json.Marshal(write.Value)
		if err != nil {
			return protocol.EdenSetAttributesReply{}, nil, false, err
		}
		names[i], values[i] = write.Attribute, raw
	}
	reply, err := drive.Send[protocol.EdenSetAttributesRequest, protocol.EdenSetAttributesReply](ctx, d, status, protocol.EdenSetAttributes,
		func(action protocol.Action) protocol.EdenSetAttributesRequest {
			return protocol.EdenSetAttributesRequest{Action: action, EntityID: entityID, Kind: kind, Attributes: names, Values: values}
		})
	if err != nil {
		return reply, nil, false, err
	}
	if reply.Found && len(reply.Writes) != len(writes) {
		return reply, nil, false, fmt.Errorf("the game answered %d writes for %d sent", len(reply.Writes), len(writes))
	}
	written := make([]writtenAttribute, 0, len(writes))
	ok := reply.Found
	for i, held := range reply.Writes {
		if held.Attribute != names[i] {
			return reply, nil, false, fmt.Errorf("the game answered for attribute %q where %q was sent", held.Attribute, names[i])
		}
		match := held.Received.Equal(held.Held)
		ok = ok && match && held.Accepted
		written = append(written, writtenAttribute{writes[i].Flag, names[i], values[i], held.Received.Display(), held.Held.Display(), held.Accepted, match})
	}
	return reply, written, ok, nil
}

type triggerCommand struct {
	bridgeFlags
	workspaceFlags
	cmd                                                                   *ra.Cmd
	used                                                                  *bool
	entity                                                                *int
	sizeM, shape, activation, ownerActivation, presence, kind, repeatable *string
	condition, onActivation, onDeactivation, timerS, timerKind, text      *string
	angleDeg                                                              *float64
	lint                                                                  *bool
}

func registerTrigger(root *ra.Cmd, stdout io.Writer) triggerCommand {
	cmd := newCommand("trigger", "Show an Eden trigger's settings, or set the ones given and report what the engine holds afterward.", stdout)
	option := func(flag, usage string, values ...string) *string {
		arg := ra.NewString(flag).SetOptional(true).SetFlagOnly(true).SetUsage(usage)
		if len(values) > 0 {
			arg = arg.SetEnumConstraint(values)
		}
		return must(arg.Register(cmd))
	}
	return triggerCommand{
		cmd: cmd, used: must(root.RegisterCmd(cmd)),
		entity: must(ra.NewInt("entity-id").SetMin(0, true).SetMax(protocol.MaxEdenID, true).
			SetUsage("The trigger's Eden ID.").Register(cmd)),
		sizeM: option("size-m", "JSON [a,b] or [a,b,height]: the area's half-extents along its own axes in meters, and its height. Without a height the area has no height limit."),
		shape: option("shape", "The area's shape.", "ellipse", "rectangle"),
		angleDeg: must(ra.NewFloat64("angle-deg").SetOptional(true).SetFlagOnly(true).
			SetUsage("The area's rotation in degrees, clockwise from north.").Register(cmd)),
		activation:      option("activation", "Who activates the trigger by being in its area.", eden.Activations.Names()...),
		ownerActivation: option("owner-activation", "Which of the owner's side activates it. It holds only once the trigger has an owner.", eden.OwnerActivations.Names()...),
		presence:        option("presence", "Whether they must be present, absent, or detected by a side.", eden.Presences...),
		kind:            option("type", "What activation does besides running the statements: a switch moves a group past its current waypoint, an end finishes the mission.", eden.TriggerTypes.Names()...),
		repeatable:      option("repeatable", "Whether the trigger can activate again after it deactivates.", "true", "false"),
		condition:       option("condition", "SQF that must return true to activate. `this` is the activation above; `thisList` the units in the area; `thisTrigger` the trigger."),
		onActivation:    option("on-activation", "SQF run when the trigger activates."),
		onDeactivation:  option("on-deactivation", "SQF run when a repeatable trigger deactivates."),
		timerS:          option("timer-s", "JSON [min,mid,max] in seconds: the condition must hold this long, a time drawn between min and max around mid."),
		timerKind:       option("timer-kind", "countdown keeps counting once started; timeout starts over when the condition stops holding.", "countdown", "timeout"),
		text:            option("text", "The trigger's label in the editor."),
		lint: must(ra.NewBool("lint").SetFlagOnly(true).
			SetUsage("Check the condition and statements for undefined local variables with HEMTT before sending.").Register(cmd)),
		bridgeFlags: registerBridgeFlags(cmd, "trigger", "10s"), workspaceFlags: registerWorkspaceFlags(cmd),
	}
}

// numbers decodes a JSON array of finite numbers of one of the given lengths.
func numbers(raw string, lengths ...int) ([]float64, error) {
	var values []float64
	if err := json.Unmarshal([]byte(raw), &values); err != nil || !slices.Contains(lengths, len(values)) {
		return nil, errors.New("is not a JSON array of numbers of the right length")
	}
	for _, value := range values {
		if math.IsNaN(value) || math.IsInf(value, 0) {
			return nil, errors.New("holds a number that is not finite")
		}
	}
	return values, nil
}

// writes turns the flags given into attribute writes, refusing a value the
// engine would hold as something else.
func (c triggerCommand) writes() ([]attributeWrite, error) {
	var writes []attributeWrite
	add := func(flag, attribute string, value any) {
		writes = append(writes, attributeWrite{flag, attribute, value})
	}
	if c.cmd.Configured("size-m") {
		size, err := numbers(*c.sizeM, 2, 3)
		if err != nil {
			return nil, fmt.Errorf("--size-m %w", err)
		}
		if len(size) == 2 {
			size = append(size, eden.Unlimited)
		} else if size[2] <= 0 {
			return nil, errors.New("--size-m has a height that is not above 0; leave the height out for no limit")
		}
		if size[0] < 0 || size[1] < 0 {
			return nil, errors.New("--size-m has a negative half-extent")
		}
		add("size-m", eden.TriggerSize, size)
	}
	if c.cmd.Configured("shape") {
		add("shape", eden.TriggerRectangle, *c.shape == "rectangle")
	}
	if c.cmd.Configured("angle-deg") {
		add("angle-deg", eden.TriggerRotation, *c.angleDeg)
	}
	for _, choice := range []struct {
		flag, attribute string
		given           *string
		words           eden.Words
	}{{"activation", eden.TriggerActivation, c.activation, eden.Activations},
		{"owner-activation", eden.TriggerOwnerActivation, c.ownerActivation, eden.OwnerActivations},
		{"type", eden.TriggerType, c.kind, eden.TriggerTypes}} {
		if c.cmd.Configured(choice.flag) {
			held, _ := choice.words.Engine(*choice.given)
			add(choice.flag, choice.attribute, held)
		}
	}
	if c.cmd.Configured("presence") {
		add("presence", eden.TriggerPresence, slices.Index(eden.Presences, *c.presence))
	}
	if c.cmd.Configured("repeatable") {
		add("repeatable", eden.TriggerRepeatable, *c.repeatable == "true")
	}
	for _, code := range []struct {
		flag, attribute string
		given           *string
	}{{"condition", eden.TriggerCondition, c.condition}, {"on-activation", eden.TriggerOnActivation, c.onActivation},
		{"on-deactivation", eden.TriggerOnDeactivation, c.onDeactivation}, {"text", eden.TriggerText, c.text}} {
		if c.cmd.Configured(code.flag) {
			add(code.flag, code.attribute, *code.given)
		}
	}
	if c.cmd.Configured("condition") && *c.condition == "" {
		return nil, errors.New("--condition is empty, and a trigger with no condition never activates; use `this` for the activation alone")
	}
	if c.cmd.Configured("timer-s") {
		timer, err := numbers(*c.timerS, 3)
		if err != nil {
			return nil, fmt.Errorf("--timer-s %w", err)
		}
		if timer[0] < 0 || timer[0] > timer[1] || timer[1] > timer[2] {
			return nil, errors.New("--timer-s must be [min,mid,max] with 0 <= min <= mid <= max")
		}
		add("timer-s", eden.TriggerTimer, timer)
	}
	if c.cmd.Configured("timer-kind") {
		add("timer-kind", eden.TriggerInterruptable, *c.timerKind == "timeout")
	}
	return writes, nil
}

// triggerSettings is a trigger as the command's own flags would set it.
type triggerSettings struct {
	SizeM           any    `json:"size_m"`
	HeightM         any    `json:"height_m"`
	Shape           string `json:"shape"`
	AngleDeg        any    `json:"angle_deg"`
	Activation      string `json:"activation"`
	OwnerActivation string `json:"owner_activation"`
	Presence        string `json:"presence"`
	Type            string `json:"type"`
	Repeatable      bool   `json:"repeatable"`
	Condition       string `json:"condition"`
	OnActivation    string `json:"on_activation"`
	OnDeactivation  string `json:"on_deactivation"`
	TimerS          any    `json:"timer_s"`
	TimerKind       string `json:"timer_kind"`
	Text            string `json:"text"`
}

func settingsOf(held map[string]protocol.Value) triggerSettings {
	settings := triggerSettings{
		SizeM: held[eden.TriggerSize].Display(), AngleDeg: held[eden.TriggerRotation].Display(), Shape: "ellipse",
		Activation:      eden.Activations.Word(held[eden.TriggerActivation].Text),
		OwnerActivation: eden.OwnerActivations.Word(held[eden.TriggerOwnerActivation].Text),
		Presence:        held[eden.TriggerPresence].Text, Type: eden.TriggerTypes.Word(held[eden.TriggerType].Text),
		Repeatable: held[eden.TriggerRepeatable].Bool, Condition: held[eden.TriggerCondition].Text,
		OnActivation: held[eden.TriggerOnActivation].Text, OnDeactivation: held[eden.TriggerOnDeactivation].Text,
		TimerS: held[eden.TriggerTimer].Display(), TimerKind: "countdown", Text: held[eden.TriggerText].Text,
	}
	if size := held[eden.TriggerSize]; size.Kind == "a" && len(size.Items) == 3 {
		settings.SizeM = []any{size.Items[0].Display(), size.Items[1].Display()}
		if height, err := strconv.ParseFloat(size.Items[2].Text, 64); err == nil && height > 0 {
			settings.HeightM = size.Items[2].Display()
		}
	}
	if held[eden.TriggerRectangle].Bool {
		settings.Shape = "rectangle"
	}
	if held[eden.TriggerInterruptable].Bool {
		settings.TimerKind = "timeout"
	}
	if index, err := strconv.ParseFloat(held[eden.TriggerPresence].Text, 64); err == nil && index >= 0 && int(index) < len(eden.Presences) {
		settings.Presence = eden.Presences[int(index)]
	}
	return settings
}

func (c triggerCommand) run(ctx context.Context, stdout, stderr io.Writer, deps Dependencies) int {
	writes, err := c.writes()
	if err != nil {
		fmt.Fprintf(stderr, "%s trigger: %v. Nothing was sent\n", name, err)
		return exitUsage
	}
	if *c.lint {
		if code := c.lintCode(ctx, stderr, deps.HEMTT, writes); code != 0 {
			return code
		}
	}
	d, ok := c.driver(stderr, deps)
	if !ok {
		return exitUsage
	}
	status, err := d.Status(ctx)
	if err != nil {
		return c.fail(stdout, stderr, err)
	}
	type output struct {
		EntityID int                `json:"entity_id"`
		Found    bool               `json:"found"`
		Kind     string             `json:"kind"`
		Writes   []writtenAttribute `json:"writes,omitempty"`
		Match    *bool              `json:"match,omitempty"`
		Trigger  *triggerSettings   `json:"trigger,omitempty"`
		Notes    []string           `json:"notes"`
	}
	if len(writes) == 0 {
		reply, err := drive.Send[protocol.EdenAttributesRequest, protocol.EdenAttributesReply](ctx, d, status, protocol.EdenAttributes,
			func(action protocol.Action) protocol.EdenAttributesRequest {
				return protocol.EdenAttributesRequest{Action: action, EntityID: *c.entity, Attributes: eden.TriggerAttributes}
			})
		if err != nil {
			return c.fail(stdout, stderr, err)
		}
		shown := output{EntityID: *c.entity, Found: reply.Found, Kind: reply.Kind, Notes: []string{}}
		switch {
		case !reply.Found:
			shown.Notes = append(shown.Notes, "No entity has this ID.")
		case reply.Kind != "trigger":
			shown.Notes = append(shown.Notes, "This entity is not a trigger. `scene --kind trigger` lists the triggers.")
		default:
			held := make(map[string]protocol.Value, len(reply.Held))
			for _, attribute := range reply.Held {
				held[attribute.Attribute] = attribute.Held
			}
			settings := settingsOf(held)
			shown.Trigger = &settings
		}
		if !printJSON(stdout, stderr, "trigger", shown) {
			return exitIncomplete
		}
		if shown.Trigger == nil {
			return exitFailed
		}
		return 0
	}
	if *c.workspace != "" {
		mission, guarded, err := c.hold(ctx, deps, d, status, false, protocol.EdenSetAttributes)
		if err != nil {
			return c.fail(stdout, stderr, err)
		}
		defer mission.Close()
		d = guarded
	}
	reply, written, matched, err := setAttributes(ctx, d, status, *c.entity, "trigger", writes)
	if err != nil {
		return c.fail(stdout, stderr, err)
	}
	result := output{EntityID: *c.entity, Found: reply.Found, Kind: reply.Kind, Writes: written, Match: &matched, Notes: []string{}}
	if !reply.Found {
		result.Notes = append(result.Notes, "No entity has this ID. Nothing was changed.")
	} else if !matched {
		result.Notes = append(result.Notes, "The engine holds a different value from one it received. The writes happened; read the trigger again before deciding what to do.")
	}
	if c.cmd.Configured("owner-activation") && !matched {
		result.Notes = append(result.Notes, "Owner activation applies only to a trigger that has an owner. Without one the engine reads it back as owner whatever was written.")
	}
	if !printJSON(stdout, stderr, "trigger", result) {
		return exitIncomplete
	}
	if !matched {
		return exitFailed
	}
	return 0
}

// lintCode checks the code the flags carry and returns 0 when it may be sent.
func (c triggerCommand) lintCode(ctx context.Context, stderr io.Writer, runner check.Runner, writes []attributeWrite) int {
	var scripts, flags []string
	for _, write := range writes {
		if code, isCode := write.Value.(string); isCode && code != "" &&
			slices.Contains([]string{eden.TriggerCondition, eden.TriggerOnActivation, eden.TriggerOnDeactivation}, write.Attribute) {
			scripts, flags = append(scripts, code), append(flags, write.Flag)
		}
	}
	if len(scripts) == 0 {
		return 0
	}
	findings, err := check.LintScripts(ctx, runner, scripts)
	if err != nil {
		fmt.Fprintf(stderr, "%s trigger: the lint could not run: %v. Nothing was sent\n", name, err)
		return exitIncomplete
	}
	code := 0
	for i, found := range findings {
		for _, finding := range found {
			fmt.Fprintf(stderr, "%s trigger: --%s line %d, column %d: %s (%s). Nothing was sent\n", name, flags[i], finding.Line, finding.Column, finding.Message, finding.Code)
			code = exitFailed
		}
	}
	return code
}

type attributesCommand struct {
	bridgeFlags
	used   *bool
	entity *int
	names  *[]string
}

func registerAttributes(root *ra.Cmd, stdout io.Writer) attributesCommand {
	cmd := newCommand("attributes", "Read named attributes of an entity in Eden.", stdout)
	return attributesCommand{
		used: must(root.RegisterCmd(cmd)),
		entity: must(ra.NewInt("entity-id").SetMin(0, true).SetMax(protocol.MaxEdenID, true).
			SetUsage("The entity's Eden ID.").Register(cmd)),
		names: must(ra.NewStringSlice("attribute").SetVariadic(true).
			SetUsage("Attribute names as `edit` takes them, such as name, init or skill.").Register(cmd)),
		bridgeFlags: registerBridgeFlags(cmd, "attributes", "10s"),
	}
}

func (c attributesCommand) run(ctx context.Context, stdout, stderr io.Writer, deps Dependencies) int {
	if !protocol.ValidEdenAttributeNames(*c.names) {
		fmt.Fprintf(stderr, "%s attributes: give 1 to %d attribute names, each of at most %d characters. Nothing was sent\n",
			name, protocol.MaxEdenAttributes, protocol.MaxEdenAttributeName)
		return exitUsage
	}
	d, ok := c.driver(stderr, deps)
	if !ok {
		return exitUsage
	}
	status, err := d.Status(ctx)
	if err != nil {
		return c.fail(stdout, stderr, err)
	}
	reply, err := drive.Send[protocol.EdenAttributesRequest, protocol.EdenAttributesReply](ctx, d, status, protocol.EdenAttributes,
		func(action protocol.Action) protocol.EdenAttributesRequest {
			return protocol.EdenAttributesRequest{Action: action, EntityID: *c.entity, Attributes: *c.names}
		})
	if err != nil {
		return c.fail(stdout, stderr, err)
	}
	type held struct {
		Attribute string `json:"attribute"`
		Held      any    `json:"held"`
	}
	output := struct {
		EntityID   int      `json:"entity_id"`
		Found      bool     `json:"found"`
		Kind       string   `json:"kind"`
		ClassName  string   `json:"class_name"`
		Attributes []held   `json:"attributes"`
		Notes      []string `json:"notes"`
	}{*c.entity, reply.Found, reply.Kind, reply.ClassName, []held{}, []string{}}
	missing := false
	for _, attribute := range reply.Held {
		output.Attributes = append(output.Attributes, held{attribute.Attribute, attribute.Held.Display()})
		missing = missing || attribute.Held.Kind == "nil"
	}
	if !reply.Found {
		output.Notes = append(output.Notes, "No entity has this ID.")
	} else if missing {
		output.Notes = append(output.Notes, "A null value means the entity holds nothing under that name: the name is wrong for this kind of entity, or the attribute is unset.")
	}
	if !printJSON(stdout, stderr, "attributes", output) {
		return exitIncomplete
	}
	if !reply.Found {
		return exitFailed
	}
	return 0
}

// connectionWord is a connection as a command names it: the wire name
// with hyphens, or the engine's class name for one the commands do not make.
func connectionWord(class string) string {
	for _, rule := range protocol.EdenConnectionRules {
		if strings.EqualFold(rule.Class, class) {
			return strings.ReplaceAll(rule.Name, "_", "-")
		}
	}
	return class
}

func connectionWords() []string {
	words := make([]string, len(protocol.EdenConnectionRules))
	for i, rule := range protocol.EdenConnectionRules {
		words[i] = strings.ReplaceAll(rule.Name, "_", "-")
	}
	return words
}

type connectCommand struct {
	bridgeFlags
	workspaceFlags
	used       *bool
	connection *string
	to         *int
	from       *[]int
	remove     *bool
}

func registerConnect(root *ra.Cmd, stdout io.Writer) connectCommand {
	cmd := newCommand("connect", "Join Eden entities, or take a connection away, and report whether each is joined afterward.", stdout)
	return connectCommand{
		used: must(root.RegisterCmd(cmd)),
		connection: must(ra.NewString("connection").SetEnumConstraint(connectionWords()).
			SetUsage("sync joins objects, logic, triggers and waypoints. trigger-owner makes one unit or group the trigger's owner. waypoint-activation makes waypoints wait for the trigger.").Register(cmd)),
		to: must(ra.NewInt("to-id").SetMin(0, true).SetMax(protocol.MaxEdenID, true).
			SetUsage("The Eden ID the others are joined to: the trigger, for trigger-owner and waypoint-activation.").Register(cmd)),
		from: must(ra.NewIntSlice("from-id").SetVariadic(true).
			SetUsage("The Eden IDs to join to it: the owner, the waypoints, or the entities to synchronize.").Register(cmd)),
		remove: must(ra.NewBool("remove").SetFlagOnly(true).
			SetUsage("Take the connections away instead of making them.").Register(cmd)),
		bridgeFlags: registerBridgeFlags(cmd, "connect", "10s"), workspaceFlags: registerWorkspaceFlags(cmd),
	}
}

func (c connectCommand) run(ctx context.Context, stdout, stderr io.Writer, deps Dependencies) int {
	request := protocol.EdenConnectRequest{Connection: strings.ReplaceAll(*c.connection, "-", "_"), FromIDs: *c.from, ToID: *c.to, Remove: *c.remove}
	if !request.Valid() {
		rule, _ := protocol.EdenConnectionRule(request.Connection)
		takes := fmt.Sprintf("1 to %d distinct Eden IDs", rule.MaxFrom)
		if rule.MaxFrom == 1 {
			takes = "one Eden ID"
		}
		fmt.Fprintf(stderr, "%s connect: %s takes %s to join, never the ID joined to. Nothing was sent\n", name, *c.connection, takes)
		return exitUsage
	}
	d, ok := c.driver(stderr, deps)
	if !ok {
		return exitUsage
	}
	status, err := d.Status(ctx)
	if err != nil {
		return c.fail(stdout, stderr, err)
	}
	if *c.workspace != "" {
		mission, guarded, err := c.hold(ctx, deps, d, status, false, protocol.EdenConnect)
		if err != nil {
			return c.fail(stdout, stderr, err)
		}
		defer mission.Close()
		d = guarded
	}
	reply, err := drive.Send[protocol.EdenConnectRequest, protocol.EdenConnectReply](ctx, d, status, protocol.EdenConnect,
		func(action protocol.Action) protocol.EdenConnectRequest {
			request.Action = action
			return request
		})
	if err != nil {
		return c.fail(stdout, stderr, err)
	}
	if len(reply.Ends) != len(request.FromIDs) {
		return c.fail(stdout, stderr, fmt.Errorf("the game answered for %d ends where %d were sent", len(reply.Ends), len(request.FromIDs)))
	}
	type end struct {
		EntityID        int    `json:"entity_id"`
		Kind            string `json:"kind"`
		ConnectedBefore bool   `json:"connected_before"`
		ConnectedAfter  bool   `json:"connected_after"`
	}
	output := struct {
		Connection string   `json:"connection"`
		Asked      string   `json:"asked"`
		ToID       int      `json:"to_id"`
		ToKind     string   `json:"to_kind"`
		Ends       []end    `json:"ends"`
		Match      bool     `json:"match"`
		Notes      []string `json:"notes"`
	}{*c.connection, "connected", *c.to, reply.ToKind, []end{}, true, []string{}}
	if *c.remove {
		output.Asked = "not_connected"
	}
	for i, held := range reply.Ends {
		if held.EntityID != request.FromIDs[i] {
			return c.fail(stdout, stderr, fmt.Errorf("the game answered for entity %d where %d was sent", held.EntityID, request.FromIDs[i]))
		}
		output.Ends = append(output.Ends, end{held.EntityID, held.Kind, held.ConnectedBefore, held.ConnectedAfter})
		output.Match = output.Match && held.ConnectedAfter != *c.remove
	}
	switch {
	case !output.Match:
		output.Notes = append(output.Notes, "Eden does not hold what was asked for at least one end. Read `connections` before deciding what to do.")
	case request.Connection == "trigger_owner" && !*c.remove:
		output.Notes = append(output.Notes, "A trigger has one owner, so this replaced any earlier one. `trigger --owner-activation` says which of the owner's group must be in the area; set `--activation none` for the owner alone to count.")
	}
	if !printJSON(stdout, stderr, "connect", output) {
		return exitIncomplete
	}
	if !output.Match {
		return exitFailed
	}
	return 0
}

type connectionsCommand struct {
	bridgeFlags
	used   *bool
	entity *int
}

func registerConnections(root *ra.Cmd, stdout io.Writer) connectionsCommand {
	cmd := newCommand("connections", "List what an Eden entity is joined to.", stdout)
	return connectionsCommand{
		used: must(root.RegisterCmd(cmd)),
		entity: must(ra.NewInt("entity-id").SetMin(0, true).SetMax(protocol.MaxEdenID, true).
			SetUsage("The entity's Eden ID.").Register(cmd)),
		bridgeFlags: registerBridgeFlags(cmd, "connections", "10s"),
	}
}

func (c connectionsCommand) run(ctx context.Context, stdout, stderr io.Writer, deps Dependencies) int {
	d, ok := c.driver(stderr, deps)
	if !ok {
		return exitUsage
	}
	status, err := d.Status(ctx)
	if err != nil {
		return c.fail(stdout, stderr, err)
	}
	reply, err := drive.Send[protocol.EdenConnectionsRequest, protocol.EdenConnectionsReply](ctx, d, status, protocol.EdenConnections,
		func(action protocol.Action) protocol.EdenConnectionsRequest {
			return protocol.EdenConnectionsRequest{Action: action, EntityID: *c.entity}
		})
	if err != nil {
		return c.fail(stdout, stderr, err)
	}
	type row struct {
		Connection string `json:"connection"`
		EntityID   int    `json:"entity_id"`
		Kind       string `json:"kind"`
	}
	output := struct {
		EntityID    int      `json:"entity_id"`
		Found       bool     `json:"found"`
		Kind        string   `json:"kind"`
		Connections []row    `json:"connections"`
		More        bool     `json:"more"`
		Notes       []string `json:"notes"`
	}{*c.entity, reply.Found, reply.Kind, []row{}, reply.More, []string{}}
	for _, connection := range reply.Connections {
		output.Connections = append(output.Connections, row{connectionWord(connection.Connection), connection.EntityID, connection.Kind})
	}
	if !reply.Found {
		output.Notes = append(output.Notes, "No entity has this ID.")
	}
	if reply.More {
		output.Notes = append(output.Notes, fmt.Sprintf("The entity has more connections than the %d listed.", protocol.MaxEdenConnections))
	}
	if !printJSON(stdout, stderr, "connections", output) {
		return exitIncomplete
	}
	if !reply.Found {
		return exitFailed
	}
	return 0
}
