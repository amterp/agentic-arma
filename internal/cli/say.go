package cli

import (
	"context"
	"fmt"
	"io"
	"strings"

	"github.com/amterp/agentic-arma/internal/bridge/drive"
	"github.com/amterp/agentic-arma/internal/bridge/protocol"
	"github.com/amterp/ra"
)

type sayCommand struct {
	bridgeFlags
	used    *bool
	as      *string
	hq      *string
	channel *string
	sound   *string
	text    *string
}

func registerSay(root *ra.Cmd, stdout io.Writer) sayCommand {
	cmd := newCommand("say", "Speak one line in the running mission, as one of its units or as a side's headquarters. See aarma guide live.", stdout)
	return sayCommand{
		used: must(root.RegisterCmd(cmd)),
		text: must(ra.NewString("text").SetUsage(fmt.Sprintf("The line, at most %d characters.", protocol.MaxSayTextChars)).Register(cmd)),
		as: must(ra.NewString("as").SetOptional(true).SetFlagOnly(true).SetExcludes([]string{"hq"}).
			SetUsage("The unit that speaks: the name of the mission variable that holds it, its ID in the recording, or player.").Register(cmd)),
		hq: must(ra.NewString("hq").SetOptional(true).SetFlagOnly(true).
			SetUsage("Speak as a side's headquarters: WEST, EAST, GUER or CIV, with an identity from CfgHQIdentities after a colon if not HQ, as in WEST:PAPA_BEAR. Side and command channels only.").Register(cmd)),
		channel: must(ra.NewString("channel").SetDefault(protocol.SaySide).SetOptional(true).SetFlagOnly(true).SetEnumConstraint(protocol.SayChannels).
			SetUsage("Where the line appears. direct shows a subtitle with the speaker's name; system has no speaker; vehicle needs a speaker in a vehicle.").Register(cmd)),
		sound: must(ra.NewString("sound").SetOptional(true).SetFlagOnly(true).
			SetUsage("A sound file in the mission's folder to play with the line: at the speaker on the direct channel, else in the player's ear. Its name only, ending in .ogg, .wss or .wav.").Register(cmd)),
		bridgeFlags: registerBridgeFlags(cmd, "say", "10s"),
	}
}

var sayProblems = map[string]string{
	protocol.SayNoUnit:     "no unit in the running mission has that variable name or that ID in the recording",
	protocol.SayUnitDead:   "that unit is dead",
	protocol.SayUnitOnFoot: "that unit is on foot, and the vehicle channel reaches a vehicle's crew",
	protocol.SayNoIdentity: "neither the mission's CfgHQIdentities nor the game's holds that identity",
}

func (c sayCommand) run(ctx context.Context, stdout, stderr io.Writer, deps Dependencies) int {
	request := protocol.SayRequest{Speaker: *c.as, Channel: *c.channel, Text: *c.text, Sound: *c.sound}
	if *c.hq != "" {
		request.HQSide, request.HQIdentity, _ = strings.Cut(*c.hq, ":")
		if request.HQIdentity == "" {
			request.HQIdentity = protocol.SayDefaultIdentity
		}
	}
	if err := request.Validate(); err != nil {
		fmt.Fprintf(stderr, "%s say: %v. Nothing was sent\n", name, err)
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
	reply, err := drive.Send[protocol.SayRequest, protocol.SayReply](ctx, d, status, protocol.Say,
		func(action protocol.Action) protocol.SayRequest {
			request.Action = action
			return request
		}, protocol.Say)
	if err != nil {
		return c.fail(stdout, stderr, err)
	}
	if reply.Problem != "" {
		problem, known := sayProblems[reply.Problem]
		if !known {
			problem = "the game gave a reason this aarma does not know"
		}
		fmt.Fprintf(stderr, "%s say: %s. Nothing was said\n", name, problem)
		return exitFailed
	}
	type sound struct {
		File      string  `json:"file"`
		DurationS float64 `json:"duration_s"`
		Note      string  `json:"note"`
	}
	result := struct {
		Outcome string `json:"outcome"`
		Channel string `json:"channel"`
		Sound   *sound `json:"sound,omitempty"`
	}{Outcome: "said", Channel: request.Channel}
	if request.Sound != "" {
		result.Sound = &sound{request.Sound, reply.SoundDurationS,
			"The engine reports one second for a file it did not find, so a duration of 1 may mean the file is not in the mission's folder."}
	}
	if !printJSON(stdout, stderr, "say", result) {
		return exitIncomplete
	}
	return 0
}
