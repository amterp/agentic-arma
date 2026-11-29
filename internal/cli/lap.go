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
	stopped       string
}

const lapLogCursor = "game-suite"

var lapStepNames = []string{"log_cursor", "edit", "save", "revision", "sync", "checkpoint", "preview_start", "wait",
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

// once is one trip round the loop. value is what this lap names the unit
// and what its script reports, so each lap's evidence is its own.
func (l *lap) once(lapName, value string) {
	var logByte string
	var revisionBefore, revisionSaved, revisionSynced string
	var previewSerial string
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
			if err == nil {
				err = errors.Join(expect(started, "revision_ran", "confirmed"), expect(started, "revision_sha256", revisionSynced))
			}
			return "ran revision " + revisionSynced, err
		},
		// One condition proves both halves: the script this lap synced ran,
		// and the unit carries the name this lap saved.
		"wait": func() (string, error) {
			condition := fmt.Sprintf(`(missionNamespace getVariable ["aarma_fixture_init", ""]) isEqualTo %q && { !isNil %q }`, value, value)
			waited, err := l.bridge("wait", condition, "--timeout", "30s")
			if err == nil {
				err = expect(waited, "outcome", "held")
			}
			return condition, err
		},
		"log_range": func() (string, error) {
			line := "aarma fixture init: " + value
			found, err := l.command("log", "--from-byte", logByte, "--search", line)
			if err != nil {
				return "", err
			}
			if shown, _ := found["entries_shown"].(float64); shown < 1 {
				return "", fmt.Errorf("the log since byte %s has no line containing %q", logByte, line)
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
			if previewSerial == "" {
				return "", errors.New("no preview of this lap's own is known to be running")
			}
			ended, err := l.bridge("preview", "end", "--preview-serial", previewSerial)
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

// restore returns the editor to the first lap's checkpoint and reads the
// unit's name back from Eden.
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
}

// runLap runs the lap twice in one game, then the restore.
func runLap(ctx context.Context, deps Dependencies, pid uint32, workspaceRoot, workspaceName, scriptsDir string, launchMS int64) gamesuite.Lap {
	l := &lap{ctx: ctx, deps: deps, pid: strconv.FormatUint(uint64(pid), 10), workspaceRoot: workspaceRoot,
		workspace: workspaceName, scriptsDir: scriptsDir}
	l.once("first", "lap_first")
	l.once("second", "lap_second")
	l.restore("lap-first", "lap_first")
	return gamesuite.NewLap(launchMS, l.steps)
}
