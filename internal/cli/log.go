package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"regexp"

	"github.com/amterp/agentic-arma/internal/gamelog"
	"github.com/amterp/ra"
)

type logCommand struct {
	used       *bool
	cmd        *ra.Cmd
	profileDir *string
	ownProfile *bool
	fileName   *string
	cursorName *string
	search     *string
	errors     *bool
	fromByte   *int64
	fromStart  *bool
	fromEnd    *bool
	limit      *int
}

var cursorNamePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,63}$`)

func registerLog(root *ra.Cmd, stdout io.Writer) logCommand {
	cmd := newCommand("log", "Read, search, or list script errors in the Arma 3 log.", stdout)
	return logCommand{
		used: must(root.RegisterCmd(cmd)),
		cmd:  cmd,
		profileDir: must(ra.NewString("profile-dir").SetOptional(true).SetFlagOnly(true).
			SetExcludes([]string{"own-profile"}).SetUsage("Directory containing game reports. Default: the last launch's report directory, else aarma's own.").Register(cmd)),
		ownProfile: must(ra.NewBool("own-profile").SetFlagOnly(true).
			SetUsage("Use the player's default Arma 3 report directory.").Register(cmd)),
		fileName: must(ra.NewString("file").SetOptional(true).SetFlagOnly(true).
			SetUsage("RPT file name within the directory. Defaults to the newest report.").Register(cmd)),
		cursorName: must(ra.NewString("cursor").SetDefault("default").SetOptional(true).SetFlagOnly(true).
			SetRegexConstraint(cursorNamePattern).SetUsage("Name of the saved read position.").Register(cmd)),
		search: must(ra.NewString("search").SetOptional(true).SetFlagOnly(true).
			SetExcludes([]string{"errors"}).SetUsage("Show lines containing this literal, case-sensitive text.").Register(cmd)),
		errors: must(ra.NewBool("errors").SetFlagOnly(true).
			SetUsage("Show script error blocks.").Register(cmd)),
		fromByte: must(ra.NewInt64("from-byte").SetOptional(true).SetFlagOnly(true).SetMin(0, true).
			SetExcludes([]string{"from-start", "from-end"}).SetUsage("Read at this byte offset without using a saved cursor.").Register(cmd)),
		fromStart: must(ra.NewBool("from-start").SetFlagOnly(true).
			SetExcludes([]string{"from-end"}).SetUsage("Reset the cursor and read from the beginning.").Register(cmd)),
		fromEnd: must(ra.NewBool("from-end").SetFlagOnly(true).
			SetUsage("Set the cursor to the current end and return an empty page.").Register(cmd)),
		limit: must(ra.NewInt("limit").SetDefault(50).SetOptional(true).SetFlagOnly(true).SetMin(1, true).SetMax(100, true).
			SetUsage("Maximum number of entries in the page.").Register(cmd)),
	}
}

func (c logCommand) run(ctx context.Context, stdout, stderr io.Writer, deps Dependencies) int {
	for _, arg := range []struct {
		name  string
		value string
	}{{"profile-dir", *c.profileDir}, {"file", *c.fileName}, {"search", *c.search}} {
		if c.cmd.Configured(arg.name) && arg.value == "" {
			fmt.Fprintf(stderr, "%s log: --%s must not be empty\n", name, arg.name)
			return exitUsage
		}
	}
	if *c.fileName != "" && !gamelog.ValidFileName(*c.fileName) {
		fmt.Fprintf(stderr, "%s log: --file must be an RPT file name within the profile directory\n", name)
		return exitUsage
	}
	dir, source, recorded, err := c.resolveProfile(deps)
	if err != nil {
		return liveError(stderr, "log", err)
	}
	opts := gamelog.Options{
		ProfileDir: dir, ProfileSource: source, FileName: *c.fileName, CursorName: *c.cursorName,
		Search: *c.search, Errors: *c.errors, FromStart: *c.fromStart, FromEnd: *c.fromEnd, Limit: *c.limit,
	}
	if c.cmd.Configured("from-byte") {
		opts.FromByte = c.fromByte
	}
	cacheDir := deps.CacheDir
	if cacheDir == nil {
		cacheDir = os.UserCacheDir
	}
	err = gamelog.Read(ctx, opts, cacheDir, func(page gamelog.Page) error {
		return json.NewEncoder(stdout).Encode(struct {
			gamelog.Page
			Launch *launchRecord `json:"launch,omitempty"`
		}{page, recorded})
	})
	if errors.Is(err, gamelog.ErrOffset) {
		fmt.Fprintf(stderr, "%s log: %v\n", name, err)
		return exitUsage
	}
	if err != nil {
		return liveError(stderr, "log", err)
	}
	return 0
}

func (c logCommand) resolveProfile(deps Dependencies) (dir, source string, recorded *launchRecord, err error) {
	return resolveProfileDir(deps, *c.profileDir, *c.ownProfile)
}

func resolveProfileDir(deps Dependencies, explicitDir string, ownProfile bool) (dir, source string, recorded *launchRecord, err error) {
	if explicitDir != "" {
		return explicitDir, "profile_dir_flag", nil, nil
	}
	source = "default"
	local, appDataErr := deps.appData()
	if ownProfile {
		source = "own_profile_flag"
	} else if appDataErr == nil {
		recorded, err = readLaunchRecord(local)
		if err != nil {
			return "", "", nil, fmt.Errorf("read last launch record: %w. Use --profile-dir or --own-profile", err)
		}
		if recorded != nil {
			return recorded.ReportDir, "last_launch", recorded, nil
		}
	}
	if deps.LogProfileDir != nil {
		dir, err = deps.LogProfileDir(ownProfile)
		return dir, source, nil, err
	}
	if appDataErr != nil {
		return "", "", nil, fmt.Errorf("locate Local AppData: %w. Use --profile-dir to select the report directory", appDataErr)
	}
	return gamelog.ProfilePath(local, ownProfile), source, nil, nil
}
