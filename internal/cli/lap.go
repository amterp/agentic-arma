package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/amterp/agentic-arma/internal/gamesuite"
	"github.com/amterp/agentic-arma/internal/playthrough"
)

// lap is the edit, save, sync, preview, observe loop, run through the
// commands themselves on a workspace the suite made.
type lap struct {
	ctx           context.Context
	deps          Dependencies
	pid           string
	workspaceRoot string
	workspace     string
	scriptsDir    string
	steps         []gamesuite.LapStep
	laps          int
	stopped       string
}

const lapLogCursor = "game-suite"

var lapStepNames = []string{"log_cursor", "edit", "place", "group", "waypoint", "trigger", "save", "revision", "sync", "save_after_sync",
	"trigger_reloaded", "checkpoint", "preview_start", "wait", "trigger_fired", "log_range", "screenshot", "preview_end"}

// lapTrigger is one trigger a lap places. Only the first should fire: the
// second waits for a side with no unit in the mission, and the third is
// where no unit is.
type lapTrigger struct {
	name, activation, positionM string
}

var lapTriggers = []lapTrigger{
	{"fired", "west", "[4000,4000,0]"},
	{"wrong_side", "east", "[4000,4000,0]"},
	{"far_away", "west", "[4000,4600,0]"},
}

// firedVariable is the mission variable a lap's trigger sets when it fires.
func firedVariable(trigger lapTrigger, value string) string {
	return "aarma_trigger_" + trigger.name + "_" + value
}

// command runs one aarma command in this process and returns the JSON
// object it printed, if it printed one.
func (l *lap) command(args ...string) (map[string]any, error) {
	var stdout, stderr bytes.Buffer
	code := Run(l.ctx, args, &stdout, &stderr, l.deps)
	var output map[string]any
	_ = json.Unmarshal(stdout.Bytes(), &output)
	if code != 0 {
		said := strings.TrimSpace(stderr.String())
		if said == "" {
			said = strings.TrimSpace(stdout.String())
		}
		return output, fmt.Errorf("`%s %s` exited %d: %s", name, strings.Join(args, " "), code, said)
	}
	return output, nil
}

func (l *lap) bridge(args ...string) (map[string]any, error) {
	return l.command(append(args, "--pid", l.pid)...)
}

func (l *lap) inWorkspace(args ...string) (map[string]any, error) {
	return l.bridge(append(args, "--workspace", l.workspace, "--workspace-root", l.workspaceRoot)...)
}

// step runs and times one step. After a failure the remaining steps are
// listed as not run, so a verdict never reads as a shorter lap.
func (l *lap) step(lapName, stepName string, act func() (string, error)) {
	step := gamesuite.LapStep{Lap: lapName, Name: stepName, Result: gamesuite.NotRun}
	switch {
	case l.stopped != "":
		step.Detail = l.stopped
	case l.ctx.Err() != nil:
		step.Detail = "the run was interrupted"
	default:
		started := l.deps.Clock.Now()
		detail, err := act()
		step.ElapsedMS = l.deps.Clock.Now().Sub(started).Milliseconds()
		step.Result, step.Detail = gamesuite.Pass, detail
		if err != nil {
			step.Result, step.Detail = gamesuite.Fail, err.Error()
			l.stopped = fmt.Sprintf("step %s of the %s lap failed", stepName, lapName)
		}
	}
	l.steps = append(l.steps, step)
}

// plainPreview starts a preview of the workspace and ends it.
func (l *lap) plainPreview() error {
	started, err := l.inWorkspace("preview", "start")
	if err == nil {
		err = expect(started, "revision_ran", "confirmed")
	}
	if err != nil {
		return err
	}
	serial, _ := started["preview_serial"].(float64)
	ended, err := l.bridge("preview", "end", "--preview-serial", strconv.Itoa(int(serial)), "--request-id", fmt.Sprint(started["preview_request_id"]))
	if err == nil {
		err = expect(ended, "mode", "eden")
	}
	return err
}

// saveFromEdenMenu runs the action Eden's own Save menu item runs, waits
// for the mission file to be rewritten, and returns the revision after it.
func (l *lap) saveFromEdenMenu() (string, error) {
	store, err := workspaceStore(l.deps, l.workspaceRoot)
	if err != nil {
		return "", err
	}
	active, err := store.Active(l.ctx, l.workspace)
	if err != nil {
		return "", err
	}
	defer active.Close()
	before, err := readFileState(active.MissionPath)
	if err != nil {
		return "", err
	}
	if _, err := l.bridge("exec", `do3DENAction "MissionSave"; true`); err != nil {
		return "", err
	}
	for range 20 {
		if after, err := readFileState(active.MissionPath); err == nil && after != before {
			return active.Revision(l.ctx)
		}
		if err := l.deps.Clock.Sleep(l.ctx, 250*time.Millisecond); err != nil {
			return "", err
		}
	}
	return "", errors.New("Eden's save action left the mission file as it was for 5 seconds")
}

func (l *lap) revision() (string, error) {
	store, err := workspaceStore(l.deps, l.workspaceRoot)
	if err != nil {
		return "", err
	}
	active, err := store.Active(l.ctx, l.workspace)
	if err != nil {
		return "", err
	}
	defer active.Close()
	return active.RevisionSHA256, nil
}

func expect(output map[string]any, field string, want any) error {
	if output[field] != want {
		return fmt.Errorf("%s is %v, want %v, in %v", field, output[field], want, output)
	}
	return nil
}

// lapEastM is how far east a lap places its unit and its waypoint.
func lapEastM(lap int) int { return 4100 + 10*lap }

// placedName is the name a lap gives the unit it places.
func placedName(value string) string { return "placed_" + value }

// once is one trip round the loop. value is what this lap names the unit
// and what its script reports, so each lap's evidence is its own.
func (l *lap) once(lapName, value string) {
	// Each lap places its unit and its waypoint somewhere of its own.
	l.laps++
	eastM := lapEastM(l.laps)
	waypointM := fmt.Sprintf("[%d,4150,0]", eastM)
	var placedID, firingTriggerID string
	var logByte string
	var revisionBefore, revisionSaved, revisionSynced string
	var previewSerial, previewRequestID string
	steps := map[string]func() (string, error){
		"log_cursor": func() (string, error) {
			page, err := l.command("log", "--from-end", "--cursor", lapLogCursor)
			next, isNumber := page["next_byte"].(float64)
			if err == nil && !isNumber {
				err = fmt.Errorf("the log page has no next_byte: %v", page)
			}
			logByte = strconv.FormatInt(int64(next), 10)
			return "", err
		},
		"edit": func() (string, error) {
			var err error
			if revisionBefore, err = l.revision(); err != nil {
				return "", err
			}
			edited, err := l.inWorkspace("edit", "1", "name", strconv.Quote(value))
			if err == nil {
				err = expect(edited, "match", true)
			}
			return "", err
		},
		"place": func() (string, error) {
			placed, err := l.inWorkspace("place", "B_Soldier_F", fmt.Sprintf("[%d,4100,0]", eastM))
			if err == nil {
				err = expect(placed, "match", true)
			}
			if err != nil {
				return "", err
			}
			id, _ := placed["created_id"].(float64)
			placedID = strconv.Itoa(int(id))
			named, err := l.inWorkspace("edit", placedID, "name", strconv.Quote(placedName(value)))
			if err == nil {
				err = expect(named, "match", true)
			}
			return "entity " + placedID, err
		},
		"group": func() (string, error) {
			groupID, err := l.fixtureGroup()
			if err != nil {
				return "", err
			}
			grouped, err := l.inWorkspace("group", groupID, placedID)
			if err == nil {
				err = expect(grouped, "match", true)
			}
			return "into group " + groupID, err
		},
		"waypoint": func() (string, error) {
			groupID, err := l.fixtureGroup()
			if err != nil {
				return "", err
			}
			added, err := l.inWorkspace("waypoint", "add", groupID, "Move", waypointM)
			if err == nil {
				err = expect(added, "match", true)
			}
			return "at " + waypointM, err
		},
		"trigger": func() (string, error) {
			var ids []string
			for _, trigger := range lapTriggers {
				placed, err := l.inWorkspace("place", "EmptyDetector", trigger.positionM, "--kind", "trigger")
				if err == nil {
					err = expect(placed, "match", true)
				}
				if err != nil {
					return "", err
				}
				created, _ := placed["created_id"].(float64)
				id := strconv.Itoa(int(created))
				set, err := l.inWorkspace("trigger", id, "--size-m", "[10,10]", "--activation", trigger.activation, "--presence", "present",
					"--condition", "this", "--on-activation", firedVariable(trigger, value)+" = true;")
				if err == nil {
					err = expect(set, "match", true)
				}
				if err != nil {
					return "", err
				}
				ids = append(ids, id)
			}
			firingTriggerID = ids[0]
			return "entities " + strings.Join(ids, ", "), nil
		},
		"save": func() (string, error) {
			saved, err := l.inWorkspace("save")
			if err == nil {
				err = expect(saved, "outcome", "saved")
			}
			revisionSaved, _ = saved["revision_sha256"].(string)
			return "", err
		},
		"revision": func() (string, error) {
			onDisk, err := l.revision()
			switch {
			case err != nil:
				return "", err
			case revisionSaved != onDisk:
				return "", fmt.Errorf("save reported revision %s and the workspace's files digest to %s", revisionSaved, onDisk)
			case revisionSaved == revisionBefore:
				return "", fmt.Errorf("the workspace's revision is %s before and after an edit was saved", revisionSaved)
			}
			return revisionSaved, nil
		},
		"sync": func() (string, error) {
			script := fmt.Sprintf("missionNamespace setVariable [\"aarma_fixture_init\", %q];\ndiag_log %q;\n", value, "aarma fixture init: "+value)
			dir := filepath.Join(l.scriptsDir, lapName)
			if err := os.MkdirAll(dir, 0o700); err != nil {
				return "", err
			}
			if err := os.WriteFile(filepath.Join(dir, "init.sqf"), []byte(script), 0o600); err != nil {
				return "", err
			}
			synced, err := l.bridge("sync", l.workspace, dir, "--workspace-root", l.workspaceRoot)
			if err == nil {
				settling, _ := synced["settling_save"].(map[string]any)
				err = errors.Join(expect(synced, "outcome", "selected"), expect(synced, "opened_in_game", true), expect(settling, "outcome", "saved"))
			}
			revisionSynced, _ = synced["revision_sha256"].(string)
			return fmt.Sprintf("copied %v bytes in %v ms, Eden loaded the copy in %v ms", synced["copied_bytes"], synced["copy_elapsed_ms"], synced["eden_load_elapsed_ms"]), err
		},
		// Eden's first save after it opens a mission rewrites it with
		// nothing edited, and sync makes that save itself.
		"save_after_sync": func() (string, error) {
			saved, err := l.inWorkspace("save")
			if err == nil {
				err = errors.Join(expect(saved, "outcome", "saved"), expect(saved, "contents_changed", false), expect(saved, "revision_sha256", revisionSynced))
			}
			return fmt.Sprint(saved["revision_sha256"]), err
		},
		// Eden has loaded the mission from the synced copy's file, so what
		// it holds now is what the saved file carried.
		"trigger_reloaded": func() (string, error) {
			shown, err := l.bridge("trigger", firingTriggerID)
			if err != nil {
				return "", err
			}
			settings, _ := shown["trigger"].(map[string]any)
			return "", errors.Join(expect(settings, "activation", "west"), expect(settings, "presence", "present"),
				expect(settings, "condition", "this"), expect(settings, "on_activation", firedVariable(lapTriggers[0], value)+" = true;"))
		},
		"checkpoint": func() (string, error) {
			saved, err := l.command("checkpoint", "create", l.workspace, "lap-"+lapName, "--workspace-root", l.workspaceRoot)
			if err == nil {
				err = expect(saved, "revision_sha256", revisionSynced)
			}
			return "", err
		},
		"preview_start": func() (string, error) {
			started, err := l.inWorkspace("preview", "start")
			if serial, isNumber := started["preview_serial"].(float64); isNumber {
				previewSerial = strconv.Itoa(int(serial))
			}
			previewRequestID, _ = started["preview_request_id"].(string)
			if err == nil {
				err = errors.Join(expect(started, "revision_ran", "confirmed"), expect(started, "revision_sha256", revisionSynced))
			}
			return "ran revision " + revisionSynced, err
		},
		// One condition proves all of it: the script this lap synced ran,
		// the unit carries the name this lap saved, and the unit this lap
		// placed is in that unit's group, whose route has this lap's waypoint.
		"wait": func() (string, error) {
			condition := fmt.Sprintf(`(missionNamespace getVariable ["aarma_fixture_init", ""]) isEqualTo %q && { !isNil %q } && { !isNil %q }`+
				` && { group %s isEqualTo group %s } && { (waypoints group %s) findIf { waypointType _x == "MOVE" && { (waypointPosition _x) distance2D [%d,4150] < 1 } } >= 0 }`,
				value, value, placedName(value), placedName(value), value, value, eastM)
			waited, err := l.bridge("wait", condition, "--timeout", "30s")
			if err == nil {
				err = expect(waited, "outcome", "held")
			}
			return condition, err
		},
		// Five seconds is ten of a trigger's half-second checks, so a
		// trigger that has not fired by then is not going to.
		"trigger_fired": func() (string, error) {
			condition := fmt.Sprintf(`!isNil %q && { time > 5 }`, firedVariable(lapTriggers[0], value))
			for _, quiet := range lapTriggers[1:] {
				condition += fmt.Sprintf(` && { isNil %q }`, firedVariable(quiet, value))
			}
			waited, err := l.bridge("wait", condition, "--timeout", "30s")
			if err == nil {
				err = expect(waited, "outcome", "held")
			}
			return condition, err
		},
		"log_range": func() (string, error) {
			line := "aarma fixture init: " + value
			// The game writes its log some seconds behind what it runs.
			for waitedMS := 0; ; waitedMS += 250 {
				found, err := l.command("log", "--from-byte", logByte, "--search", line)
				if err != nil {
					return "", err
				}
				if shown, _ := found["entries_shown"].(float64); shown >= 1 {
					break
				}
				if waitedMS >= 10_000 {
					return "", fmt.Errorf("the log since byte %s has no line containing %q, 10 seconds after the script that writes it ran", logByte, line)
				}
				if err := l.deps.Clock.Sleep(l.ctx, 250*time.Millisecond); err != nil {
					return "", err
				}
			}
			problems, err := l.command("log", "--from-byte", logByte, "--errors")
			if err != nil {
				return "", err
			}
			if shown, _ := problems["entries_shown"].(float64); shown != 0 {
				return "", fmt.Errorf("the log since byte %s has script errors: %v", logByte, problems["entries"])
			}
			return "from byte " + logByte, nil
		},
		"screenshot": func() (string, error) {
			shot, err := l.bridge("screenshot")
			if err == nil {
				err = expect(shot, "outcome", "written")
			}
			size, _ := shot["size_bytes"].(float64)
			return fmt.Sprintf("%d bytes", int64(size)), err
		},
		"preview_end": func() (string, error) {
			if previewSerial == "" || previewRequestID == "" {
				return "", errors.New("no preview of this lap's own is known to be running")
			}
			ended, err := l.bridge("preview", "end", "--preview-serial", previewSerial, "--request-id", previewRequestID)
			if err == nil {
				err = expect(ended, "mode", "eden")
			}
			return "", err
		},
	}
	for _, stepName := range lapStepNames {
		l.step(lapName, stepName, steps[stepName])
	}
}

// Where the scenario steps place their own units, east of everything the
// fixture and the laps hold. The conformance cases move the fixture's units
// between groups, so these steps rely on none of them.
const (
	walkerStartM = "[4200,4000,0]"
	bystanderM   = "[4250,4000,0]"
	ownerStartM  = "[4275,4000,0]"
)

var scenarioStepNames = []string{"route", "owner", "roles", "settings", "crew", "save", "sync", "connections_reloaded", "roles_reloaded",
	"settings_reloaded", "preview_start", "roles_held", "settings_held", "crew_held", "held", "released", "preview_end",
	"save_before_preview", "plain_preview", "save_after_preview", "eden_save_after_preview"}

// scenario proves in one preview that what the scenario commands set up
// works, beyond reading back: a waypoint waits for the trigger it is tied
// to, an owned trigger fires for its owner and not for another unit of the
// owner's side, the player is the unit named, a playable unit can be
// switched to, an init runs, the mission starts on the date, at the time
// and in the weather set, a vehicle placed with crew has its driver in the
// seat, and a unit's init seats it in that vehicle.
func (l *lap) scenario() {
	const lapName = "scenario"
	var waitingTriggerID, ownedTriggerID, bystanderID, ownerID, revisionBeforePreview string
	var revisionSynced, previewSerial, previewRequestID string
	created := func(args ...string) (string, error) {
		placed, err := l.inWorkspace(args...)
		if err == nil {
			err = expect(placed, "match", true)
		}
		id, _ := placed["created_id"].(float64)
		return strconv.Itoa(int(id)), err
	}
	// soldier places a unit, names it, and returns its ID and its group's.
	soldier := func(positionM, unitName string) (string, string, error) {
		placed, err := l.inWorkspace("place", "B_Soldier_F", positionM)
		if err == nil {
			err = expect(placed, "match", true)
		}
		if err != nil {
			return "", "", err
		}
		held, _ := placed["held"].(map[string]any)
		id, _ := held["entity_id"].(float64)
		groupID, isNumber := held["group_id"].(float64)
		if !isNumber {
			return "", "", fmt.Errorf("the placed unit reports no group: %v", placed)
		}
		unitID := strconv.Itoa(int(id))
		named, err := l.inWorkspace("edit", unitID, "name", strconv.Quote(unitName))
		if err == nil {
			err = expect(named, "match", true)
		}
		return unitID, strconv.Itoa(int(groupID)), err
	}
	matched := func(args ...string) error {
		output, err := l.inWorkspace(args...)
		if err == nil {
			err = expect(output, "match", true)
		}
		return err
	}
	const held = `time > 5 && { currentWaypoint group aarma_walker == 1 } && { aarma_walker distance2D [4200,4000] < 3 }` +
		` && { isNil "aarma_go_fired" } && { isNil "aarma_owner_fired" }`
	const released = `currentWaypoint group aarma_walker == 2 && { aarma_walker distance2D [4200,4000] > 5 }` +
		` && { !isNil "aarma_go_fired" } && { !isNil "aarma_owner_fired" }`
	const rolesHeld = `player isEqualTo aarma_bystander && { aarma_owner in switchableUnits } && { !(aarma_walker in switchableUnits) }` +
		` && { (missionNamespace getVariable ["aarma_init_ran", objNull]) isEqualTo aarma_bystander }`
	const crewHeld = `alive driver aarma_car && { aarma_rider in crew aarma_car } && { count crew aarma_car == 2 }`
	// Rain needs cloud cover to fall from, so the overcast is high.
	const settingsHeld = `(date select [0, 3]) isEqualTo [2031,3,9] && { abs (daytime - 5.5) < 0.1 } && { abs (overcast - 0.75) < 0.05 }` +
		` && { abs (fog - 0.25) < 0.05 } && { abs (rain - 0.5) < 0.1 }`
	steps := map[string]func() (string, error){
		// The first waypoint is where the unit stands, so nothing but the
		// trigger keeps the unit from going on to the second.
		"route": func() (string, error) {
			_, walkerGroupID, err := soldier(walkerStartM, "aarma_walker")
			if err != nil {
				return "", err
			}
			first, err := created("waypoint", "add", walkerGroupID, "Move", walkerStartM)
			if err != nil {
				return "", err
			}
			if _, err := created("waypoint", "add", walkerGroupID, "Move", "[4200,4100,0]"); err != nil {
				return "", err
			}
			if waitingTriggerID, err = created("place", "EmptyDetector", "[4200,4300,0]", "--kind", "trigger"); err != nil {
				return "", err
			}
			return "waypoint " + first + " waits for trigger " + waitingTriggerID, errors.Join(
				matched("trigger", waitingTriggerID, "--condition", `missionNamespace getVariable ["aarma_go", false]`, "--on-activation", "aarma_go_fired = true;"),
				matched("connect", "waypoint-activation", waitingTriggerID, first))
		},
		// The owner stands 25 meters outside the area. With no side
		// activation, only an owner can fire the trigger, so it is the
		// firing once the owner enters that proves the connection. The unit
		// of the owner's side inside from the start shows only that owning
		// a trigger does not let the rest of the side fire it.
		"owner": func() (string, error) {
			var err error
			if bystanderID, _, err = soldier(bystanderM, "aarma_bystander"); err != nil {
				return "", err
			}
			if ownerID, _, err = soldier(ownerStartM, "aarma_owner"); err != nil {
				return "", err
			}
			if ownedTriggerID, err = created("place", "EmptyDetector", bystanderM, "--kind", "trigger"); err != nil {
				return "", err
			}
			return "trigger " + ownedTriggerID + " is owned by entity " + ownerID, errors.Join(
				matched("connect", "trigger-owner", ownedTriggerID, ownerID),
				matched("trigger", ownedTriggerID, "--size-m", "[8,8]", "--activation", "none", "--owner-activation", "owner",
					"--condition", "this", "--on-activation", "aarma_owner_fired = true;"))
		},
		// The fixture's first unit is the player until now, so the preview
		// can only pass if the role moved.
		"roles": func() (string, error) {
			return "player " + bystanderID + ", playable " + ownerID, errors.Join(
				matched("player", bystanderID), matched("playable", ownerID),
				matched("edit", bystanderID, "init", strconv.Quote("aarma_init_ran = this;")))
		},
		"save": func() (string, error) {
			saved, err := l.inWorkspace("save")
			if err == nil {
				err = expect(saved, "outcome", "saved")
			}
			return "", err
		},
		"roles_reloaded": func() (string, error) {
			shown, err := l.bridge("player")
			if err != nil {
				return "", err
			}
			playable, _ := shown["playable_ids"].([]any)
			if fmt.Sprint(shown["player_id"]) != bystanderID || len(playable) != 1 || fmt.Sprint(playable[0]) != ownerID {
				return "", fmt.Errorf("after the reload Eden holds player %v and playable %v, want %s and [%s]", shown["player_id"], playable, bystanderID, ownerID)
			}
			return "", nil
		},
		// The rider is placed before the car: its init names the car, and
		// seating by init was measured with the unit placed first.
		"crew": func() (string, error) {
			riderID, _, err := soldier("[4300,4000,0]", "aarma_rider")
			if err != nil {
				return "", err
			}
			placed, err := l.inWorkspace("place", "C_Offroad_01_F", "[4310,4000,0]", "--crewed")
			if err == nil {
				err = errors.Join(expect(placed, "match", true), expect(placed, "other_entity_count_changes", false))
			}
			if err != nil {
				return "", err
			}
			held, _ := placed["held"].(map[string]any)
			crew, _ := placed["crew"].([]any)
			carID := fmt.Sprint(held["entity_id"])
			return fmt.Sprintf("car %s with %d crew", carID, len(crew)), errors.Join(
				matched("edit", carID, "name", strconv.Quote("aarma_car")),
				matched("edit", riderID, "init", strconv.Quote("this moveInCargo aarma_car;")))
		},
		"crew_held": func() (string, error) {
			waited, err := l.bridge("wait", crewHeld, "--timeout", "20s")
			if err == nil {
				err = expect(waited, "outcome", "held")
			}
			return crewHeld, err
		},
		"settings": func() (string, error) {
			return "", matched("mission", "--date", "2031-03-09", "--time", "05:30", "--overcast", "0.75", "--fog", "0.25", "--rain", "0.5")
		},
		"settings_reloaded": func() (string, error) {
			shown, err := l.bridge("mission")
			if err != nil {
				return "", err
			}
			held := map[string]string{}
			settings, _ := shown["settings"].([]any)
			for _, row := range settings {
				setting, _ := row.(map[string]any)
				held[fmt.Sprint(setting["setting"])] = fmt.Sprint(setting["held"])
			}
			for setting, want := range map[string]string{"date": "[2031 3 9]", "time_h": "5.5", "overcast": "0.75", "rain_forced": "true", "rain": "0.5"} {
				if held[setting] != want {
					return "", fmt.Errorf("after the reload the mission holds %s for %s, want %s", held[setting], setting, want)
				}
			}
			return "", nil
		},
		"settings_held": func() (string, error) {
			waited, err := l.bridge("wait", settingsHeld, "--timeout", "20s")
			if err == nil {
				err = expect(waited, "outcome", "held")
			}
			return settingsHeld, err
		},
		"roles_held": func() (string, error) {
			waited, err := l.bridge("wait", rolesHeld, "--timeout", "20s")
			if err == nil {
				err = expect(waited, "outcome", "held")
			}
			return rolesHeld, err
		},
		"sync": func() (string, error) {
			dir := filepath.Join(l.scriptsDir, lapName)
			if err := os.MkdirAll(dir, 0o700); err != nil {
				return "", err
			}
			if err := os.WriteFile(filepath.Join(dir, "init.sqf"), []byte("diag_log \"aarma fixture init: scenario\";\n"), 0o600); err != nil {
				return "", err
			}
			synced, err := l.bridge("sync", l.workspace, dir, "--workspace-root", l.workspaceRoot)
			if err == nil {
				err = errors.Join(expect(synced, "outcome", "selected"), expect(synced, "opened_in_game", true))
			}
			revisionSynced, _ = synced["revision_sha256"].(string)
			return "", err
		},
		// Eden has loaded the synced copy's file, so these connections are
		// ones the saved file carried.
		"connections_reloaded": func() (string, error) {
			for triggerID, want := range map[string]string{waitingTriggerID: "waypoint-activation", ownedTriggerID: "trigger-owner"} {
				listed, err := l.bridge("connections", triggerID)
				if err != nil {
					return "", err
				}
				rows, _ := listed["connections"].([]any)
				if len(rows) != 1 {
					return "", fmt.Errorf("trigger %s has %d connections after the reload, want one %s: %v", triggerID, len(rows), want, listed)
				}
				row, _ := rows[0].(map[string]any)
				if err := expect(row, "connection", want); err != nil {
					return "", err
				}
			}
			return "", nil
		},
		"preview_start": func() (string, error) {
			started, err := l.inWorkspace("preview", "start")
			if serial, isNumber := started["preview_serial"].(float64); isNumber {
				previewSerial = strconv.Itoa(int(serial))
			}
			previewRequestID, _ = started["preview_request_id"].(string)
			if err == nil {
				err = errors.Join(expect(started, "revision_ran", "confirmed"), expect(started, "revision_sha256", revisionSynced))
			}
			return "ran revision " + revisionSynced, err
		},
		"held": func() (string, error) {
			waited, err := l.bridge("wait", held, "--timeout", "30s")
			if err == nil {
				err = expect(waited, "outcome", "held")
			}
			return held, err
		},
		"released": func() (string, error) {
			if _, err := l.bridge("exec", "aarma_go = true; aarma_owner setPos "+bystanderM+"; true"); err != nil {
				return "", err
			}
			waited, err := l.bridge("wait", released, "--timeout", "30s")
			if err == nil {
				err = expect(waited, "outcome", "held")
			}
			return released, err
		},
		"preview_end": func() (string, error) {
			if previewSerial == "" || previewRequestID == "" {
				return "", errors.New("no preview of the scenario steps' own is known to be running")
			}
			ended, err := l.bridge("preview", "end", "--preview-serial", previewSerial, "--request-id", previewRequestID)
			if err == nil {
				err = expect(ended, "mode", "eden")
			}
			return "", err
		},
		// A preview leaves the editor camera changed by float noise, and
		// the mission file stores the camera. These three require that a
		// save after a preview, with nothing edited, writes the same bytes.
		"save_before_preview": func() (string, error) {
			saved, err := l.inWorkspace("save")
			if err == nil {
				err = expect(saved, "outcome", "saved")
			}
			revisionBeforePreview = fmt.Sprint(saved["revision_sha256"])
			return revisionBeforePreview, err
		},
		"plain_preview": func() (string, error) { return "", l.plainPreview() },
		"save_after_preview": func() (string, error) {
			saved, err := l.inWorkspace("save")
			if err == nil {
				err = errors.Join(expect(saved, "outcome", "saved"), expect(saved, "contents_changed", false))
			}
			if err == nil && fmt.Sprint(saved["revision_sha256"]) != revisionBeforePreview {
				err = fmt.Errorf("the save after a preview gave revision %v, and the save before it %s", saved["revision_sha256"], revisionBeforePreview)
			}
			return fmt.Sprint(saved["revision_sha256"]), err
		},
		// A save from Eden's own menu does not go through the bridge's
		// save, so the camera must already be back when the preview ends.
		"eden_save_after_preview": func() (string, error) {
			if err := l.plainPreview(); err != nil {
				return "", err
			}
			revision, err := l.saveFromEdenMenu()
			if err == nil && revision != revisionBeforePreview {
				err = fmt.Errorf("a save from Eden's menu after a preview gave revision %s, and the save before the preview %s", revision, revisionBeforePreview)
			}
			return revision, err
		},
	}
	for _, stepName := range scenarioStepNames {
		l.step(lapName, stepName, steps[stepName])
	}
}

// fixtureGroup is the Eden ID of the group the fixture's first unit is in.
func (l *lap) fixtureGroup() (string, error) {
	page, err := l.bridge("scene", "--kind", "object", "--limit", "1")
	if err != nil {
		return "", err
	}
	entities, _ := page["entities"].([]any)
	if len(entities) == 1 {
		unit, _ := entities[0].(map[string]any)
		id, isNumber := unit["group_id"].(float64)
		if unit["entity_id"] == float64(1) && isNumber {
			return strconv.Itoa(int(id)), nil
		}
	}
	return "", fmt.Errorf("the scene's first object is not entity 1 in a group: %v", page)
}

// placedAt lists the names of the objects Eden holds within a meter of
// where a lap placed its unit. A unit loaded from a mission file reads back
// a few centimeters from where it was placed.
func (l *lap) placedAt(lap int) ([]string, error) {
	eastM := lapEastM(lap)
	page, err := l.bridge("scene", "--kind", "object", "--area-m", fmt.Sprintf("[%d,4099,%d,4101]", eastM-1, eastM+1))
	names := []string{}
	entities, _ := page["entities"].([]any)
	for _, entity := range entities {
		unit, _ := entity.(map[string]any)
		name, _ := unit["name"].(string)
		names = append(names, name)
	}
	return names, err
}

// restore returns the editor to the first lap's checkpoint and reads back
// from Eden what that lap had saved and what the later one added.
func (l *lap) restore(checkpoint, value string) {
	l.step("after", "restore", func() (string, error) {
		restored, err := l.bridge("restore", l.workspace, checkpoint, "--workspace-root", l.workspaceRoot)
		if err == nil {
			err = errors.Join(expect(restored, "outcome", "selected"), expect(restored, "opened_in_game", true))
		}
		return "", err
	})
	l.step("after", "restored_name", func() (string, error) {
		held, err := l.bridge("exec", `get3DENEntity 1 get3DENAttribute "name"`)
		if text, _ := held["value"].(string); err == nil && !strings.Contains(text, strconv.Quote(value)) {
			err = fmt.Errorf("Eden holds the name %s after the restore, want %q", text, value)
		}
		return "", err
	})
	l.step("after", "restored_scene", func() (string, error) {
		kept, err := l.placedAt(1)
		if err != nil {
			return "", err
		}
		gone, err := l.placedAt(2)
		if err == nil && (len(kept) != 1 || kept[0] != placedName(value) || len(gone) != 0) {
			err = fmt.Errorf("after the restore Eden holds %q where the first lap placed its unit and %q where the second did, want only %q at the first",
				kept, gone, placedName(value))
		}
		return "", err
	})
}

// suiteScenario is the scenario test the suite runs on its fixture
// mission: the fixture's player in a preview at four times speed.
const suiteScenario = `version: 1
wall_limit_seconds: 60
time_acceleration: 4
assertions:
  - name: the fixture's player is alive in the preview
    condition: |
      alive player && isPlayer player
    true_within_sim_seconds: 5
  - name: the fixture's player stays alive
    condition: |
      !alive player
    false_for_sim_seconds: 10
`

// scenarioTest runs suiteScenario through aarma test, with its file and
// verdict in testDir, which must be outside the workspace root.
func (l *lap) scenarioTest(testDir string) {
	var recordingID string
	l.step("after", "scenario_test", func() (string, error) {
		testFile, verdictFile := filepath.Join(testDir, "scenario.yaml"), filepath.Join(testDir, "scenario.verdict.json")
		if err := os.MkdirAll(testDir, 0o700); err != nil {
			return "", err
		}
		if err := os.WriteFile(testFile, []byte(suiteScenario), 0o600); err != nil {
			return "", err
		}
		_, ran := l.inWorkspace("test", testFile, "--verdict", verdictFile)
		var verdict struct {
			Verdict string `json:"verdict"`
			Mission struct {
				RevisionRan string `json:"revision_ran"`
			} `json:"mission"`
			Counts      map[string]int `json:"counts"`
			Playthrough struct {
				ID string `json:"id"`
			} `json:"playthrough"`
		}
		body, err := os.ReadFile(verdictFile)
		if err == nil {
			err = json.Unmarshal(body, &verdict)
		}
		if err != nil {
			return "", errors.Join(ran, fmt.Errorf("the scenario verdict could not be read: %w", err))
		}
		detail := fmt.Sprintf("verdict %s, revision_ran %s, assertions: %d passed, %d failed, %d unjudged, %d not run", verdict.Verdict,
			verdict.Mission.RevisionRan, verdict.Counts["pass"], verdict.Counts["fail"], verdict.Counts["unjudged"], verdict.Counts["not_run"])
		if ran == nil && (verdict.Verdict != "pass" || verdict.Mission.RevisionRan != "confirmed") {
			ran = errors.New("aarma test exited 0 without a confirmed pass: " + detail)
		}
		if ran != nil {
			return "", fmt.Errorf("%w (%s)", ran, detail)
		}
		recordingID = verdict.Playthrough.ID
		return detail, nil
	})
	l.step("after", "scenario_recording", func() (string, error) {
		return l.testRecording(recordingID)
	})
}

// testRecording checks the recording the game made of the scenario test's
// preview: the verdict names it, every line of it parses, and it runs from
// the preview's start to the bridge ending the mission.
func (l *lap) testRecording(id string) (string, error) {
	if id == "" {
		return "", errors.New("the scenario verdict names no playthrough, so the game recorded no preview that names the test's start request. Check that the addon's recorder started (the game's report holds an `aarma playthrough marker` line per mission) and that `aarma playthrough list` shows room in the directory")
	}
	local, err := l.deps.appData()
	if err != nil {
		return "", err
	}
	store, err := playthrough.OpenStore(local)
	if err != nil {
		return "", err
	}
	recording, err := store.Read(id)
	if err != nil {
		return "", err
	}
	timeline := playthrough.Build(recording)
	bridgeEnded := slices.ContainsFunc(timeline.Events, func(event playthrough.TimelineEvent) bool {
		return event.Kind == string(playthrough.KindBridgeEnd)
	})
	detail := fmt.Sprintf("%s: %d lines, %d player samples, closed %t", id, len(recording.Records)+1, len(timeline.Player), timeline.Closed)
	switch {
	case !recording.Problems.None():
		problems, _ := json.Marshal(recording.Problems)
		return "", fmt.Errorf("the recording does not parse cleanly (%s): %s", detail, problems)
	case playthrough.Origin(recording.Open) != playthrough.OriginBridgePreview:
		return "", fmt.Errorf("the recording's origin is %s, want %s (%s)", playthrough.Origin(recording.Open), playthrough.OriginBridgePreview, detail)
	case len(timeline.Player) == 0 || !bridgeEnded || !timeline.Closed:
		return "", fmt.Errorf("the recording does not run from a player sample through the bridge ending the mission to its close (%s, bridge_end %t)", detail, bridgeEnded)
	}
	return detail, nil
}

// runLap runs the lap twice in one game, then the restore, then the
// suite's scenario test, whose files go in testDir, then the scenario steps.
func runLap(ctx context.Context, deps Dependencies, pid uint32, workspaceRoot, workspaceName, scriptsDir, testDir string, launchMS int64) gamesuite.Lap {
	l := &lap{ctx: ctx, deps: deps, pid: strconv.FormatUint(uint64(pid), 10), workspaceRoot: workspaceRoot,
		workspace: workspaceName, scriptsDir: scriptsDir}
	l.once("first", "lap_first")
	l.once("second", "lap_second")
	l.restore("lap-first", "lap_first")
	l.scenarioTest(testDir)
	l.scenario()
	return gamesuite.NewLap(launchMS, l.steps)
}
