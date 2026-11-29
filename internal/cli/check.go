package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/amterp/agentic-arma/internal/check"
	"github.com/amterp/agentic-arma/internal/gamedata"
	"github.com/amterp/ra"
)

const exitIncomplete = 3
const maxShownFindings = 20

var admittedLints = map[string]bool{}

type checkCommand struct {
	used, allLints, corpus *bool
	path, modset           *string
}

func registerCheck(root *ra.Cmd, stdout io.Writer) checkCommand {
	cmd := newCommand("check", "Check mission structure and SQF scripts in an Arma 3 mission folder. No rules are admitted yet, so plain check runs nothing and exits 3; --all-lints runs the opt-in checks and needs HEMTT on PATH.", stdout)
	return checkCommand{
		used: must(root.RegisterCmd(cmd)),
		path: must(ra.NewString("path").SetUsage("Mission folder or corpus root.").Register(cmd)),
		allLints: must(ra.NewBool("all-lints").
			SetUsage("Run structural rules and HEMTT lints awaiting admission.").Register(cmd)),
		corpus: must(ra.NewBool("corpus").
			SetUsage("Run opt-in checks on every mission below the path.").Register(cmd)),
		modset: must(ra.NewString("modset").SetFlagOnly(true).SetOptional(true).
			SetUsage("Check class names against the classes dump whose modset fingerprint starts with this, whatever game is running. Default: the running game's, else the newest.").Register(cmd)),
	}
}

// classCatalog finds the classes dump the class name rule reads and prints
// what the rule will cover. It returns nil, having said why, when the rule
// cannot run: no dump, or a dump of another modset than the running game's.
func (command checkCommand) classCatalog(ctx context.Context, stdout io.Writer, deps Dependencies) check.ClassCatalog {
	classes, source, err := loadClasses(ctx, deps, *command.modset)
	if err != nil {
		reason := err.Error()
		if errors.Is(err, gamedata.ErrNoDump) {
			reason += " on this machine. Open the game in Eden and run `" + name + " dump classes`"
		}
		fmt.Fprintf(stdout, "Class names were not checked: %s.\n", reason)
		return nil
	}
	// A game that could not be asked may have other mods loaded, and the
	// dump read was then only the newest.
	known := source.ComparedWithGame == gamedata.Match || source.ComparedWithGame == gamedata.NoGameRunning
	if !known && *command.modset == "" {
		fmt.Fprintf(stdout, "Class names were not checked: the classes dump is not known to be of the running game's modset (%s): %s. To check against this dump anyway, pass --modset %.12s.\n",
			source, source.ComparisonDetail, source.ModsetFingerprint)
		return nil
	}
	fmt.Fprintf(stdout, "Class names are checked against the classes dump (%s).\n", source)
	fmt.Fprintf(stdout, "The class name rule covers %s.\n", check.ClassNameCoverage)
	return classes
}

func (command checkCommand) run(ctx context.Context, stdout, stderr io.Writer, deps Dependencies) int {
	runner := deps.HEMTT
	if !*command.allLints && !*command.corpus && len(admittedLints) == 0 {
		fmt.Fprintln(stderr, "No lint rules have been admitted yet. Use `aarma check --all-lints <mission>` to run opt-in checks.")
		return exitIncomplete
	}
	paths := []string{*command.path}
	if *command.corpus {
		var err error
		paths, err = check.Corpus(*command.path)
		if err != nil {
			fmt.Fprintf(stderr, "%s check: %q\n", name, err.Error())
			return exitIncomplete
		}
	}
	fmt.Fprintln(stdout, "HEMTT may download its own reference data.")
	version, err := check.Version(ctx, runner)
	if err != nil {
		fmt.Fprintf(stderr, "%s check: %q\n", name, err.Error())
		return exitIncomplete
	}
	fmt.Fprintf(stdout, "HEMTT %q\n", version)
	all := *command.allLints || *command.corpus
	if all {
		fmt.Fprintln(stdout, "Running structural rules and HEMTT's non-pedantic lints. These rules are awaiting in-game and corpus verification.")
	}
	summary := checkSummary{codes: make(map[string]int), datasets: make(map[string]bool)}
	var classes check.ClassCatalog
	if all {
		classes = command.classCatalog(ctx, stdout, deps)
		summary.classesUnchecked = classes == nil
	}
	for _, mission := range paths {
		if ctx.Err() != nil {
			fmt.Fprintf(stderr, "%s check: %v\n", name, ctx.Err())
			return exitIncomplete
		}
		summary.missions++
		report, err := check.Mission(ctx, runner, mission, classes)
		missionLabel := missionName(*command.path, mission, *command.corpus)
		incomplete := summary.addFindings(stdout, report.Findings, all, missionLabel)
		if err != nil || incomplete {
			summary.incomplete++
		}
		if err != nil {
			if summary.shown < maxShownFindings {
				if *command.corpus {
					fmt.Fprintf(stderr, "%s check: %q: %q\n", name, missionLabel, err.Error())
				} else {
					fmt.Fprintf(stderr, "%s check: %q\n", name, err.Error())
				}
				summary.shown++
			}
			continue
		}
		summary.files += report.Files
		summary.fields += report.Fields
		if report.Dataset != "" {
			summary.datasets[report.Dataset] = true
		}
	}
	return summary.print(stdout, *command.corpus)
}

type checkSummary struct {
	missions, incomplete, files, fields, findings, blocked, shown int
	codes                                                         map[string]int
	datasets                                                      map[string]bool
	// classesUnchecked marks a run whose class name rule could not run.
	classesUnchecked bool
}

func (s *checkSummary) addFindings(out io.Writer, findings []check.Finding, all bool, mission string) bool {
	incomplete := false
	for _, finding := range findings {
		if finding.Incomplete {
			incomplete = true
			s.blocked++
		} else if all || admittedLints[finding.Code] {
			s.findings++
		} else {
			continue
		}
		code := finding.Code
		if code == "" {
			code = "HEMTT"
		}
		s.codes[code]++
		if s.shown == maxShownFindings {
			continue
		}
		printFinding(out, mission, finding, code)
		s.shown++
	}
	return incomplete
}

func printFinding(out io.Writer, mission string, finding check.Finding, code string) {
	if mission != "" {
		fmt.Fprintf(out, "%q ", mission)
	}
	if finding.Incomplete {
		fmt.Fprint(out, "Incomplete ")
	}
	if finding.Structural {
		fmt.Fprintf(out, "Mission data %s %s %q", finding.Severity, code, finding.File)
		if finding.Line > 0 {
			fmt.Fprintf(out, ":%d", finding.Line)
		}
		if finding.Field != "" {
			fmt.Fprintf(out, " field %q", finding.Field)
		}
	} else {
		printHEMTTLocation(out, finding, code)
	}
	message := finding.Message
	if len(message) > 1024 {
		end := 1024
		for end > 0 && !utf8.RuneStart(message[end]) {
			end--
		}
		message = message[:end] + "..."
	}
	fmt.Fprintf(out, " %q\n", message)
}

func printHEMTTLocation(out io.Writer, finding check.Finding, code string) {
	fmt.Fprintf(out, "HEMTT data %s %s", finding.Severity, code)
	if finding.Field != "" {
		fmt.Fprintf(out, " %q", finding.File)
		if finding.FieldLine > 0 {
			fmt.Fprintf(out, ":%d", finding.FieldLine)
		}
		fmt.Fprintf(out, " field %q (script %d:%d)", finding.Field, finding.Line, finding.Column)
	} else if finding.File != "" {
		fmt.Fprintf(out, " %q:%d:%d", finding.File, finding.Line, finding.Column)
	}
}

func missionName(root, path string, corpus bool) string {
	if !corpus {
		return ""
	}
	rel, err := filepath.Rel(root, path)
	if err != nil {
		return path
	}
	return filepath.ToSlash(rel)
}

func (s checkSummary) print(out io.Writer, corpus bool) int {
	if len(s.datasets) > 0 {
		var descriptions []string
		for dataset := range s.datasets {
			descriptions = append(descriptions, dataset)
		}
		slices.Sort(descriptions)
		fmt.Fprintf(out, "HEMTT reference data: %s.\n", strings.Join(descriptions, "; "))
	}
	fmt.Fprintf(out, "Missions: %d. SQF files staged: %d. Embedded fields staged: %d.\n", s.missions, s.files, s.fields)
	fmt.Fprintf(out, "Lint findings: %d. Blocking diagnostics: %d. Incomplete missions: %d.\n", s.findings, s.blocked, s.incomplete)
	if corpus && len(s.codes) > 0 {
		var codes []string
		for code := range s.codes {
			codes = append(codes, code)
		}
		slices.Sort(codes)
		for _, code := range codes {
			fmt.Fprintf(out, "%s %d\n", code, s.codes[code])
		}
	}
	if s.shown == maxShownFindings {
		fmt.Fprintf(out, "Displayed up to %d diagnostics. Totals include all missions.\n", maxShownFindings)
	}
	if s.classesUnchecked {
		fmt.Fprintln(out, "Coverage is incomplete: class names were not checked.")
	}
	if s.incomplete > 0 || s.classesUnchecked {
		return exitIncomplete
	}
	if s.findings > 0 {
		return 1
	}
	return 0
}
