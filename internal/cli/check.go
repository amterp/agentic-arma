package cli

import (
	"context"
	"fmt"
	"io"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/amterp/agentic-arma/internal/check"
	"github.com/amterp/ra"
)

const exitIncomplete = 3
const maxShownFindings = 20

var admittedLints = map[string]bool{}

type checkCommand struct {
	used, allLints, corpus *bool
	path                   *string
}

func registerCheck(root *ra.Cmd, stdout io.Writer) checkCommand {
	cmd := newCommand("check", "Check mission structure and SQF scripts in an Arma 3 mission folder.", stdout)
	return checkCommand{
		used: must(root.RegisterCmd(cmd)),
		path: must(ra.NewString("path").SetUsage("Mission folder or corpus root.").Register(cmd)),
		allLints: must(ra.NewBool("all-lints").
			SetUsage("Run structural rules and HEMTT lints awaiting admission.").Register(cmd)),
		corpus: must(ra.NewBool("corpus").
			SetUsage("Run opt-in checks on every mission below the path.").Register(cmd)),
	}
}

func (command checkCommand) run(ctx context.Context, stdout, stderr io.Writer, runner check.Runner) int {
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
		fmt.Fprintln(stdout, "Classname check skipped. No game classname catalog is available.")
	}
	summary := checkSummary{codes: make(map[string]int), datasets: make(map[string]bool)}
	for _, mission := range paths {
		if ctx.Err() != nil {
			fmt.Fprintf(stderr, "%s check: %v\n", name, ctx.Err())
			return exitIncomplete
		}
		summary.missions++
		report, err := check.Mission(ctx, runner, mission)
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
	if s.incomplete > 0 {
		return exitIncomplete
	}
	if s.findings > 0 {
		return 1
	}
	return 0
}
