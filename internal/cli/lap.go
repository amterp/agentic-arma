package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/amterp/agentic-arma/internal/gamesuite"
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

var lapStepNames = []string{"log_cursor", "edit", "place", "group", "waypoint", "save", "revision", "sync", "checkpoint", "preview_start", "wait",
	"log_range", "screenshot", "preview_end"}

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
	var placedID string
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
				err = errors.Join(expect(synced, "outcome", "selected"), expect(synced, "opened_in_game", true))
			}
			revisionSynced, _ = synced["revision_sha256"].(string)
			return fmt.Sprintf("copied %v bytes in %v ms, Eden loaded the copy in %v ms", synced["copied_bytes"], synced["copy_elapsed_ms"], synced["eden_load_elapsed_ms"]), err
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

// scenario runs suiteScenario through aarma test, with its file and
// verdict in testDir, which must be outside the workspace root.
func (l *lap) scenario(testDir string) {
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
			Counts map[string]int `json:"counts"`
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
		return detail, nil
	})
}

// runLap runs the lap twice in one game, then the restore, then the
// suite's scenario test, whose files go in testDir.
func runLap(ctx context.Context, deps Dependencies, pid uint32, workspaceRoot, workspaceName, scriptsDir, testDir string, launchMS int64) gamesuite.Lap {
	l := &lap{ctx: ctx, deps: deps, pid: strconv.FormatUint(uint64(pid), 10), workspaceRoot: workspaceRoot,
		workspace: workspaceName, scriptsDir: scriptsDir}
	l.once("first", "lap_first")
	l.once("second", "lap_second")
	l.restore("lap-first", "lap_first")
	l.scenario(testDir)
	return gamesuite.NewLap(launchMS, l.steps)
}
