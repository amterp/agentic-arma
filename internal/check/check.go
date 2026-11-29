package check

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

const (
	maxConfigBytes = 32 << 20
	projectTOML    = `name = "Mission check"
prefix = "aarma"
[version]
major = 0
minor = 0
patch = 0
git_hash = 0
`
	// HEMTT reports a command or event that needs a newer game than the
	// addon's requiredVersion, and a missing requiredVersion counts as 0.
	addonConfig = `class CfgPatches { class aarma_mission { requiredVersion = ` + OldestSupportedGameVersion +
		`; requiredAddons[] = {}; }; };` + "\n"
)

// OldestSupportedGameVersion is the oldest Arma 3 version the project
// supports (decision supported-game-version).
const OldestSupportedGameVersion = "2.22"

type Report struct {
	Files    int
	Fields   int
	Dataset  string
	Findings []Finding
}

var compiledFiles = regexp.MustCompile(`Compiled ([0-9]+) sqf files`)

func Version(ctx context.Context, runner Runner) (string, error) {
	result, err := runner.Run(ctx, "", "--version")
	if err != nil {
		return "", err
	}
	version, ok := strings.CutPrefix(strings.TrimSpace(result.Stdout), "hemtt ")
	if result.ExitCode != 0 || !ok || version == "" || strings.ContainsAny(version, "\r\n") {
		return "", fmt.Errorf("HEMTT did not report its version")
	}
	return version, nil
}

func stageProject(project string) (string, error) {
	addon := filepath.Join(project, "addons", "mission")
	source := filepath.Join(addon, "source")
	for _, dir := range []string{filepath.Join(project, ".hemtt"), source} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return "", err
		}
	}
	for _, file := range []struct{ path, content string }{
		{filepath.Join(project, ".hemtt", "project.toml"), projectTOML},
		{filepath.Join(addon, "$PBOPREFIX$"), "aarma\\addons\\mission\n"},
		{filepath.Join(addon, "config.cpp"), addonConfig},
	} {
		if err := os.WriteFile(file.path, []byte(file.content), 0o600); err != nil {
			return "", err
		}
	}
	return source, nil
}

// Mission checks one mission folder. The class name rule runs when classes
// is not nil.
func Mission(ctx context.Context, runner Runner, mission string, classes ClassCatalog) (Report, error) {
	project, err := os.MkdirTemp("", "aarma-check-*")
	if err != nil {
		return Report{}, err
	}
	defer os.RemoveAll(project)
	source, err := stageProject(project)
	if err != nil {
		return Report{}, err
	}
	inputs, err := copyMission(mission, source)
	if err != nil {
		return Report{}, err
	}
	sqm, binary, err := textMission(ctx, runner, project, inputs.sqm)
	if err != nil {
		return Report{}, err
	}
	report := Report{}
	if inputs.description != nil {
		description, problem := parseConfig(inputs.description)
		if problem != nil {
			report.Findings = append(report.Findings, configFinding(descriptionExt, problem, false))
		} else {
			report.Findings = append(report.Findings, checkFunctionFiles(description, inputs.files)...)
		}
	}
	config, problem := parseConfig(sqm)
	if problem != nil {
		report.Findings = append(report.Findings, configFinding(missionSQM, problem, binary))
		return report, nil
	}
	report.Findings = append(report.Findings, checkEntityIDs(config, binary)...)
	if classes != nil {
		report.Findings = append(report.Findings, checkClassNames(config, binary, classes)...)
	}
	embedded, err := extractScripts(config)
	if err != nil {
		return report, err
	}
	fields, err := writeScripts(source, embedded, binary)
	if err != nil {
		return report, err
	}
	result, err := runner.Run(ctx, project, "check", "--no-color")
	if err != nil {
		return report, err
	}
	findings := readFindings(project, result, fields, binary)
	if result.ExitCode != 0 && len(findings) == 0 {
		return report, fmt.Errorf("HEMTT check exited %d without a readable diagnostic", result.ExitCode)
	}
	count := 0
	if match := compiledFiles.FindStringSubmatch(result.Stdout); match != nil {
		count, _ = strconv.Atoi(match[1])
	}
	if count != inputs.sqfFiles+len(fields) {
		findings = append(findings, Finding{
			Code: "HEMTT", Severity: "error", Incomplete: true,
			Message: fmt.Sprintf("HEMTT accounted for %d of %d staged SQF inputs", count, inputs.sqfFiles+len(fields)),
		})
	}
	dataset := "revision not reported by HEMTT"
	if strings.Contains(result.Stdout, "falling back to bundled version") {
		dataset = "bundled with HEMTT"
	}
	report.Files, report.Fields, report.Dataset = inputs.sqfFiles, len(fields), dataset
	report.Findings = append(report.Findings, findings...)
	return report, nil
}

type missionInputs struct {
	sqm, description []byte
	sqfFiles         int
	files            map[string]bool
}

func copyMission(mission, dest string) (missionInputs, error) {
	root, err := os.OpenRoot(mission)
	if err != nil {
		return missionInputs{}, err
	}
	defer root.Close()
	inputs := missionInputs{files: make(map[string]bool)}
	var found bool
	err = fs.WalkDir(root.FS(), ".", func(rel string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if rel == "." {
			return nil
		}
		if entry.Type()&fs.ModeSymlink != 0 {
			return fmt.Errorf("mission contains a symbolic link at %q", rel)
		}
		local := filepath.FromSlash(rel)
		if entry.IsDir() {
			children, err := fs.ReadDir(root.FS(), rel)
			if err != nil {
				return err
			}
			for _, child := range children {
				if isMissionFile(child) {
					return fs.SkipDir
				}
			}
			return os.Mkdir(filepath.Join(dest, local), 0o700)
		}
		if !entry.Type().IsRegular() {
			return fmt.Errorf("mission contains a non-regular file at %q", rel)
		}
		input, err := root.Open(local)
		if err != nil {
			return err
		}
		defer input.Close()
		content := io.Reader(input)
		file := strings.ToLower(rel)
		inputs.files[file] = true
		switch file {
		case missionSQM:
			if found {
				return fmt.Errorf("mission contains more than one mission.sqm")
			}
			found = true
			inputs.sqm, err = readConfigData(input, missionSQM)
			return err
		case descriptionExt:
			if inputs.description != nil {
				return fmt.Errorf("mission contains more than one description.ext")
			}
			inputs.description, err = readConfigData(input, descriptionExt)
			if err != nil {
				return err
			}
			content = bytes.NewReader(inputs.description)
		}
		if filepath.Ext(file) == ".sqf" {
			inputs.sqfFiles++
		}
		output, err := os.OpenFile(filepath.Join(dest, local), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if err != nil {
			return err
		}
		_, copyErr := io.Copy(output, content)
		return errors.Join(copyErr, output.Close())
	})
	if err == nil && !found {
		err = fmt.Errorf("mission folder is missing mission.sqm")
	}
	return inputs, err
}

func readConfigData(input io.Reader, name string) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(input, maxConfigBytes+1))
	if err == nil && len(data) > maxConfigBytes {
		return nil, fmt.Errorf("%s exceeds %d bytes", name, maxConfigBytes)
	}
	return data, err
}

func textMission(ctx context.Context, runner Runner, project string, data []byte) ([]byte, bool, error) {
	if !bytes.HasPrefix(data, []byte("\x00raP")) {
		return data, false, nil
	}
	input, output := "mission.sqm", "mission-text.sqm"
	if err := os.WriteFile(filepath.Join(project, input), data, 0o600); err != nil {
		return nil, true, err
	}
	result, err := runner.Run(ctx, project, "utils", "config", "derapify", input, output, "--no-color")
	if err != nil {
		return nil, true, err
	}
	if result.ExitCode != 0 {
		return nil, true, fmt.Errorf("HEMTT could not convert binarized mission.sqm (exit %d)", result.ExitCode)
	}
	file, err := os.Open(filepath.Join(project, output))
	if err != nil {
		return nil, true, fmt.Errorf("HEMTT did not write converted mission.sqm: %w", err)
	}
	defer file.Close()
	text, err := readConfigData(file, missionSQM)
	return text, true, err
}

func writeScripts(source string, scripts []embeddedScript, binary bool) (map[string]embeddedScript, error) {
	files := make(map[string]embeddedScript, len(scripts))
	for i, script := range scripts {
		if problem := embeddedPreprocessing(script.code); problem != "" {
			location := "mission.sqm"
			if !binary {
				location = fmt.Sprintf("mission.sqm:%d", script.line)
			}
			return nil, fmt.Errorf("%s field %q contains %s. HEMTT preprocesses field text before linting", location, script.field, problem)
		}
		name := fmt.Sprintf("aarma-field-%05d.sqf", i+1)
		file, err := os.OpenFile(filepath.Join(source, name), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if err != nil {
			return nil, fmt.Errorf("stage embedded script for %s: %w", script.field, err)
		}
		_, writeErr := io.WriteString(file, script.code+"\n")
		if err := errors.Join(writeErr, file.Close()); err != nil {
			return nil, err
		}
		files[name] = script
	}
	return files, nil
}

func Corpus(dir string) ([]string, error) {
	var missions []string
	err := filepath.WalkDir(dir, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if isMissionFile(entry) {
			missions = append(missions, filepath.Dir(path))
		}
		return nil
	})
	if err == nil && len(missions) == 0 {
		err = fmt.Errorf("no mission.sqm files found below the corpus directory")
	}
	return missions, err
}

func isMissionFile(entry fs.DirEntry) bool {
	return entry.Type().IsRegular() && strings.EqualFold(entry.Name(), "mission.sqm")
}
