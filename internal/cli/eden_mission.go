package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"slices"
	"time"

	"github.com/amterp/agentic-arma/internal/bridge/client"
	"github.com/amterp/agentic-arma/internal/bridge/drive"
	"github.com/amterp/agentic-arma/internal/bridge/protocol"
	"github.com/amterp/agentic-arma/internal/eden"
	"github.com/amterp/ra"
)

// missionSettings names each date and weather attribute as `mission` shows
// it, with its unit where it has one.
var missionSettings = map[string]string{
	eden.IntelDate: "date", eden.IntelTimeH: "time_h", eden.IntelOvercast: "overcast", eden.IntelOvercastForecast: "overcast_forecast",
	eden.IntelFog: "fog", eden.IntelFogForecast: "fog_forecast", eden.IntelRainForced: "rain_forced", eden.IntelRain: "rain",
	eden.IntelRainForecast: "rain_forecast", eden.IntelForecastAfterS: "forecast_after_s",
}

type missionCommand struct {
	bridgeFlags
	workspaceFlags
	cmd                                                              *ra.Cmd
	used                                                             *bool
	date, timeOfDay, section, attribute, value                       *string
	overcast, overcastForecast, fog, fogForecast, rain, rainForecast *float64
}

func registerMission(root *ra.Cmd, stdout io.Writer) missionCommand {
	cmd := newCommand("mission", "Show the mission's date, time and weather in Eden, or set the ones given and report what the engine holds afterward.", stdout)
	text := func(flag, usage string) *string {
		return must(ra.NewString(flag).SetOptional(true).SetFlagOnly(true).SetUsage(usage).Register(cmd))
	}
	share := func(flag, usage string) *float64 {
		return must(ra.NewFloat64(flag).SetOptional(true).SetFlagOnly(true).SetMin(0, true).SetMax(1, true).SetUsage(usage).Register(cmd))
	}
	return missionCommand{
		cmd: cmd, used: must(root.RegisterCmd(cmd)),
		date:             text("date", "The mission's date as YYYY-MM-DD."),
		timeOfDay:        text("time", "The time of day the mission starts at, as HH:MM. The engine holds it in hours."),
		overcast:         share("overcast", "Cloud cover at the start, 0 to 1."),
		overcastForecast: share("overcast-forecast", "Cloud cover the weather moves toward, 0 to 1."),
		fog:              share("fog", "Fog at the start, 0 to 1. Its decay and base height stay as they are."),
		fogForecast:      share("fog-forecast", "Fog the weather moves toward, 0 to 1."),
		rain:             share("rain", "Rain at the start, 0 to 1. Setting it also stops rain from following the cloud cover."),
		rainForecast:     share("rain-forecast", "Rain the weather moves toward, 0 to 1. Setting it also stops rain from following the cloud cover."),
		attribute:        text("attribute", "Any other mission attribute by its name: with --value it is written, without it read."),
		value:            text("value", "With --attribute: the JSON value to write."),
		section: must(ra.NewString("section").SetOptional(true).SetFlagOnly(true).SetDefault(eden.Intel).SetEnumConstraint(protocol.EdenMissionSections).
			SetUsage("With --attribute: the section of mission attributes it is in.").Register(cmd)),
		bridgeFlags: registerBridgeFlags(cmd, "mission", "10s"), workspaceFlags: registerWorkspaceFlags(cmd),
	}
}

type missionWrite struct {
	flag, section, attribute string
	value                    any
}

func (c missionCommand) run(ctx context.Context, stdout, stderr io.Writer, deps Dependencies) int {
	usage := func(format string, args ...any) int {
		fmt.Fprintf(stderr, "%s mission: %s. Nothing was sent\n", name, fmt.Sprintf(format, args...))
		return exitUsage
	}
	var writes []missionWrite
	intel := func(flag, attribute string, value any) {
		writes = append(writes, missionWrite{flag, eden.Intel, attribute, value})
	}
	if c.cmd.Configured("date") {
		day, err := time.Parse(time.DateOnly, *c.date)
		if err != nil {
			return usage("--date wants a date as YYYY-MM-DD")
		}
		intel("date", eden.IntelDate, []int{day.Year(), int(day.Month()), day.Day()})
	}
	if c.cmd.Configured("time") {
		clock, err := time.Parse("15:04", *c.timeOfDay)
		if err != nil {
			return usage("--time wants a time of day as HH:MM")
		}
		intel("time", eden.IntelTimeH, float64(clock.Hour())+float64(clock.Minute())/60)
	}
	for _, share := range []struct {
		flag, attribute string
		value           *float64
	}{{"overcast", eden.IntelOvercast, c.overcast}, {"overcast-forecast", eden.IntelOvercastForecast, c.overcastForecast},
		{"fog", eden.IntelFog, c.fog}, {"fog-forecast", eden.IntelFogForecast, c.fogForecast},
		{"rain", eden.IntelRain, c.rain}, {"rain-forecast", eden.IntelRainForecast, c.rainForecast}} {
		if c.cmd.Configured(share.flag) {
			intel(share.flag, share.attribute, *share.value)
		}
	}
	if c.cmd.Configured("rain") || c.cmd.Configured("rain-forecast") {
		intel("", eden.IntelRainForced, true)
	}
	reads := slices.Clone(eden.IntelNames)
	readSection := eden.Intel
	switch {
	case c.cmd.Configured("value") && !c.cmd.Configured("attribute"):
		return usage("--value needs --attribute")
	case c.cmd.Configured("section") && !c.cmd.Configured("attribute"):
		return usage("--section needs --attribute")
	case c.cmd.Configured("attribute") && len(writes) > 0:
		return usage("give --attribute on its own, without the date and weather flags")
	case c.cmd.Configured("attribute") && !protocol.ValidEdenAttributeNames([]string{*c.attribute}):
		return usage("--attribute wants a name of at most %d characters", protocol.MaxEdenAttributeName)
	case c.cmd.Configured("value"):
		// The same values `edit` takes: an object has no engine value.
		if value, err := protocol.Received(json.RawMessage(*c.value)); err != nil || value.Kind == "nil" {
			return usage("--value wants a JSON string, number, boolean or array of those")
		}
		writes = append(writes, missionWrite{"", *c.section, *c.attribute, json.RawMessage(*c.value)})
	case c.cmd.Configured("attribute"):
		reads, readSection = []string{*c.attribute}, *c.section
	}

	d, ok := c.driver(stderr, deps)
	if !ok {
		return exitUsage
	}
	status, err := d.Status(ctx)
	if err != nil {
		return c.fail(stdout, stderr, err)
	}
	if len(writes) == 0 {
		return c.show(ctx, stdout, stderr, d, status, readSection, reads)
	}
	if *c.workspace != "" {
		mission, guarded, err := c.hold(ctx, deps, d, status, false, protocol.EdenMissionSet)
		if err != nil {
			return c.fail(stdout, stderr, err)
		}
		defer mission.Close()
		d = guarded
	}
	notes := []string{}
	// Fog is held as value, decay and base height. A bare number makes the
	// engine hold garbage, so the two the command does not set are read
	// first and written back.
	for i, write := range writes {
		if write.attribute != eden.IntelFog && write.attribute != eden.IntelFogForecast || write.flag == "" {
			continue
		}
		held, err := readMission(ctx, d, status, eden.Intel, []string{write.attribute})
		if err != nil {
			return c.fail(stdout, stderr, err)
		}
		fog := []any{write.value, 0, 0}
		if now := held[0].Held; now.Kind == "a" && len(now.Items) == 3 && now.Items[1].Kind == "n" && now.Items[2].Kind == "n" {
			fog[1], fog[2] = now.Items[1].Display(), now.Items[2].Display()
		} else {
			notes = append(notes, fmt.Sprintf("%s did not hold a value, a decay and a base height, so the decay and base were written as 0.", write.attribute))
		}
		writes[i].value = fog
	}
	request := protocol.EdenMissionSetRequest{}
	for _, write := range writes {
		raw, err := json.Marshal(write.value)
		if err != nil {
			return c.fail(stdout, stderr, err)
		}
		request.Sections, request.Attributes, request.Values = append(request.Sections, write.section), append(request.Attributes, write.attribute), append(request.Values, raw)
	}
	reply, err := drive.Send[protocol.EdenMissionSetRequest, protocol.EdenMissionSetReply](ctx, d, status, protocol.EdenMissionSet,
		func(action protocol.Action) protocol.EdenMissionSetRequest {
			request.Action = action
			return request
		})
	if err != nil {
		return c.fail(stdout, stderr, err)
	}
	if len(reply.Writes) != len(writes) {
		return c.fail(stdout, stderr, fmt.Errorf("the game answered %d writes for %d sent", len(reply.Writes), len(writes)))
	}
	type written struct {
		Flag      string          `json:"flag,omitempty"`
		Section   string          `json:"section"`
		Attribute string          `json:"attribute"`
		Asked     json.RawMessage `json:"asked"`
		Received  any             `json:"received"`
		Held      any             `json:"held"`
		Match     bool            `json:"match"`
	}
	output := struct {
		Writes []written `json:"writes"`
		Match  bool      `json:"match"`
		Notes  []string  `json:"notes"`
	}{Writes: []written{}, Match: true, Notes: notes}
	for i, held := range reply.Writes {
		if held.Section != writes[i].section || held.Attribute != writes[i].attribute {
			return c.fail(stdout, stderr, fmt.Errorf("the game answered for %s %q where %s %q was sent", held.Section, held.Attribute, writes[i].section, writes[i].attribute))
		}
		match := held.Received.Equal(held.Held)
		output.Match = output.Match && match
		output.Writes = append(output.Writes, written{writes[i].flag, held.Section, held.Attribute, request.Values[i], held.Received.Display(), held.Held.Display(), match})
		if held.Held.Kind == "nil" {
			output.Notes = append(output.Notes, fmt.Sprintf("The mission holds nothing under %s %q: the engine ignores a name it does not know.", held.Section, held.Attribute))
		}
	}
	if !output.Match {
		output.Notes = append(output.Notes, "The engine does not hold what was asked. It checks no value: read the attribute first and write one of the same shape.")
	}
	if !printJSON(stdout, stderr, "mission", output) {
		return exitIncomplete
	}
	if !output.Match {
		return exitFailed
	}
	return 0
}

func readMission(ctx context.Context, d drive.Driver, status client.Status, section string, names []string) ([]protocol.EdenHeldMissionAttribute, error) {
	sections := slices.Repeat([]string{section}, len(names))
	reply, err := drive.Send[protocol.EdenMissionGetRequest, protocol.EdenMissionGetReply](ctx, d, status, protocol.EdenMissionGet,
		func(action protocol.Action) protocol.EdenMissionGetRequest {
			return protocol.EdenMissionGetRequest{Action: action, Sections: sections, Attributes: names}
		})
	if err != nil {
		return nil, err
	}
	if len(reply.Held) != len(names) {
		return nil, fmt.Errorf("the game answered %d mission attributes for %d asked", len(reply.Held), len(names))
	}
	for i, held := range reply.Held {
		if held.Section != section || held.Attribute != names[i] {
			return nil, fmt.Errorf("the game answered for %s %q where %s %q was asked", held.Section, held.Attribute, section, names[i])
		}
	}
	return reply.Held, nil
}

func (c missionCommand) show(ctx context.Context, stdout, stderr io.Writer, d drive.Driver, status client.Status, section string, names []string) int {
	held, err := readMission(ctx, d, status, section, names)
	if err != nil {
		return c.fail(stdout, stderr, err)
	}
	type setting struct {
		Setting   string `json:"setting,omitempty"`
		Section   string `json:"section"`
		Attribute string `json:"attribute"`
		Held      any    `json:"held"`
	}
	output := struct {
		Settings []setting `json:"settings"`
		Notes    []string  `json:"notes"`
	}{Settings: []setting{}, Notes: []string{}}
	for _, attribute := range held {
		row := setting{Section: section, Attribute: attribute.Attribute, Held: attribute.Held.Display()}
		if section == eden.Intel {
			row.Setting = missionSettings[attribute.Attribute]
		}
		output.Settings = append(output.Settings, row)
		if attribute.Held.Kind == "nil" {
			output.Notes = append(output.Notes, fmt.Sprintf("The mission holds nothing under %s %q.", section, attribute.Attribute))
		}
	}
	if !printJSON(stdout, stderr, "mission", output) {
		return exitIncomplete
	}
	return 0
}
