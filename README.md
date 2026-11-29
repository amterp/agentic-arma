# agentic-arma

Tools that let an AI coding agent build single-player Arma 3 scenarios and check that they work.

The CLI can run SQF, read game logs, manage mission copies, look up reference and notes, and
check mission scripts.
[docs/design.md](docs/design.md) describes how the parts fit together.

Run `aarma guide` for the scenario workflow, or read the [agent guide](docs/agent-guide.md).
Both [release archives](docs/releases.md) include a skill you can install in an agent harness.

The project has three parts:

- **A live bridge** into the running game and its Eden editor, so an agent can place units, run
  script, read the game's log, take screenshots and run scripted tests of a scenario.
- **Offline checks** that find defects in a mission folder in seconds, without starting the game.
- **A knowledge base**: a locally built index of the Bohemia Interactive wiki, data dumped from
  the game (the classes in your modset, terrain), and reviewed notes.

It covers the Eden editor and single-player missions on Windows. Multiplayer is out of scope.

Get the Windows bridge and CLI or the Linux CLI from [GitHub Releases](https://github.com/amterp/agentic-arma/releases).
See [release verification](docs/releases.md) to check a download or rebuild it from its tag.

## Live bridge

Extract the Windows release into a directory and keep `@aarma` beside `aarma.exe`. To build
the same layout for development, run this from Linux or WSL with Go, HEMTT, and MinGW-w64 on
`PATH`:

```sh
scripts/build-windows <output-directory>
```

Put the output on the Windows disk when building from WSL. Load the built mod in 64-bit Arma 3 with
BattlEye disabled, then open a mission in Eden or single-player. Run the Windows CLI on the game
machine from the desktop or an SSH login as the same Windows user.

```sh
aarma status
aarma exec '1 + 1'
aarma exec --timeout 8s --script=- < probe.sqf
```

Use `--pid` if more than one game is running. Both commands default to five seconds and accept a
timeout of up to 30 seconds. The minimum is 1 ms for `status` and 20 ms for `exec`. The complete
request or reply fits in 256 KiB, including the JSON envelope. `status` reports the game mode,
whether the simulation is paused, protocol version, capabilities, and game and editor generations.

`exec` reports the SQF type and text, or a JSON null for nil, and the script errors the game reported
during the call. An empty error list does not establish success. An undefined variable in unscheduled
SQF can produce no error event. If the engine ends the request before it returns, the addon reports
`aborted` when a later frame detects the interruption. Errors reported between the abort and that
frame can be included. Each error includes its position in bytes. The response flags an error
list that exceeded its size limit.

Use `aarma exec --lint <script>` or `aarma wait --lint <condition>` to check for undefined local
variables before sending anything. The flag invokes HEMTT once, which may download its own
reference data. If HEMTT flags a local or cannot complete the check, the command reports
`sent: false` and exits. HEMTT checks standalone source after preprocessing. It cannot tell
which globals your mission provides. Both commands can run without HEMTT when you omit the flag.

Before any SQF runs, the addon can reject an expired request or one for an earlier editor session.
If SQF may have run and its reply is lost, `aarma` reports `indeterminate` and the request ID. Check the
game state before deciding whether to try again.

| Exit code | Live command outcome |
|---|---|
| 0 | Bridge status confirmed or execution returned a result |
| 1 | Lint found an undefined local, the addon rejected the request, execution aborted, or the game reported a script error |
| 2 | Invalid command arguments or script input |
| 3 | Lint incomplete, bridge unavailable, protocol mismatch, or reply too large to return |
| 4 | Execution indeterminate |

### Work on a mission copy

```sh
aarma workspace create demo path/to/mission.VR
aarma sync demo path/to/edited-files init.sqf scripts/check.sqf
aarma checkpoint create demo baseline
aarma launch --workspace demo
```

The workspace holds a full copy under `%LOCALAPPDATA%/aarma/workspaces`. Pass `--workspace-root`
to use a different directory. The commands print the mission path and a SHA-256 digest of the
files in it. Use `aarma workspace list` and `aarma checkpoint list demo` to find copies. A
checkpoint captures what Eden already saved to disk.

Sync makes a new copy of the workspace's mission with one batch of script files installed, and
selects it: the mission path it prints is a new one, and the earlier copy stays as it was. Omit
the file names to install every supported script and include file under the source directory.
`mission.sqm` and files absent from the batch are carried over. Beside a running game, sync has
Eden open the new copy, which costs one mission load and drops unsaved edits, so run `aarma save`
first: sync refuses while Eden holds unsaved changes. Source trees must contain ordinary local
files and Windows-safe paths.

`aarma restore demo baseline` makes a checkpoint the workspace's mission again the same way.
[The warm lap](docs/lap.md) walks through the whole loop and what each step costs.

Run `aarma workspace prune demo` on the Windows game machine to preview old copies and their
sizes. Add `--apply` to remove copies that sync carried forward, unchanged stages that were
never selected, and copies whose revision is still in the selected copy or a checkpoint.
An old copy with unique saved work needs an explicit `--apply --copy <id>`. Repeat `--copy`
to remove several specific copies. The selected copy, checkpoints and any copy the game
may still hold are kept. While Eden could save, a matching selected revision alone does
not qualify an old copy for plain apply.

The result reports eligible or reclaimed file bytes. Windows can hold an old copy open until
the game exits. Prune checks for junctions in aarma's default profile and the managed profile
from its latest launch. Junctions left in older custom profiles may need manual cleanup.

`aarma launch` opens a workspace by name or by its active mission path. To look at a mission
outside the workspace root, pass `--allow-original-mission` with its path.

### Read and edit the Eden scene

Run these commands while the workspace copy is open in Eden.

```sh
aarma scene --kind object --limit 8
aarma scene --kind object --after-id 9 --layer-id 2 --name lookout
aarma place Land_HelipadEmpty_F '[4200,4200,0]'
aarma group 0 3 5
aarma waypoint add 0 Move '[4250,4200,0]'
aarma waypoint list 0
aarma delete 9
```

Use the IDs from your scene. `scene` can filter by kind, direct layer ID, name, and an inclusive
rectangle such as `--area-m '[4000,4000,4500,4400]'`. A page returns up to 16 entities by default
and up to 32 with `--limit`. Continue with the same filters and the returned `next_after_id` until
it is null. If a filter takes longer than the command's time limit, a page with `partial: true`
can contain fewer matches and still have a next ID. Pages read the live editor. Start a new listing
after editing or opening a different mission. `waypoint list` uses the same continuation in route
order.

Positions are `[east, north, height above terrain]` in meters. A scene row whose entity has no
position returns JSON null. `place` takes an object class by default. Use `--kind` for a trigger,
logic, or marker. Vehicles are placed empty. Placing a unit can also create a group. A waypoint's
type is found whatever its case and reads back as the game spells it, such as `Move`.

Add `--workspace <name>` to `place`, `delete`, `group` or `waypoint add`, and the game refuses
the write unless Eden still has that workspace's selected mission open.

A write reports what Eden holds afterward and whether it matches the request. Placement includes
the position difference in meters. Compare the before and after counts to see added or removed
entities. Deleting a group can also remove its units and waypoints. Each write is one undo step in
Eden. Exit 1 means the requested result was refused or did not match, and exit 4 means the effect
is indeterminate. Read the scene before deciding whether to retry an indeterminate write.

### Test a scenario

```sh
aarma test tests/convoy.yaml --workspace demo
aarma test tests/convoy.yaml --validate-only --lint
```

A test file names SQF conditions and the mission time each must turn true within, or stay false
for. `aarma test` saves the workspace's mission from Eden, previews it, evaluates the conditions,
ends the preview and writes a verdict record. Exit code 0 means every assertion passed, 1 that
one failed, and 3 that the run could not decide. `--lint` checks the file's SQF for undefined
local variables with HEMTT first. [docs/scenario-tests.md](docs/scenario-tests.md)
has the format and the rules. The command has run against the fake game only.

### Read the game log

`aarma log` reads the newest RPT by modification time, even after the game exits. It uses the
report directory from the last start accepted by Windows and shows whether a process was observed.
Without a record it uses `%LOCALAPPDATA%/aarma/profile`. Use `--own-profile` for the player's
report directory or `--profile-dir` for a manual launch or archived report. Use `--file` to
select a specific RPT by name within that directory.

```sh
aarma log --search "Warning:"
aarma log --cursor scenario --from-end
# After running the scenario:
aarma log --cursor scenario --errors
aarma log --file example.rpt --from-byte 0
```

Each call returns one JSON page labeled `untrusted_game_log`. The page names the report, the
selection rule, the byte range, and how many lines were scanned. Repeat the command while `more`
is true. A `pending` page is waiting for the game to finish writing a line or an error block.
The page reports bytes omitted when a record is too large to display. The error view groups
recognized script errors and reports them without assigning them to an `exec` request.

The CLI saves the read position per profile, file selector, and named cursor in its user cache.
Plain reads, search, and the error view advance the same cursor. Use separate cursor names for
independent reads. `--from-start` resets a cursor and `--from-byte` reads without advancing one.
When a newer report replaces the current one, the page gives the old file name, its saved offset,
and any unread bytes still available. Use `--file` with `--from-byte` to read that range.

Exit code 0 means the log page was read, including pages with script errors, 2 means invalid
arguments, and 3 means the read or cursor update could not complete.

## Command reference

Install `aarma` with `go install ./cmd/aarma` from the repository root. Fetch the data once and
search the local index.

```sh
aarma wiki fetch
aarma wiki search select
aarma wiki search Frame --kind event --limit 5
```

`fetch` downloads a pinned revision of the [ACE command dataset](https://github.com/acemod/arma3-wiki)
and prints its commit and date. `search` reads the local cache. An exact match includes every syntax
variant, argument and return type, and locality. A partial name shows a page of matching names.

## Reviewed knowledge notes

```sh
aarma notes search fromjson
aarma notes probe --timeout 5s
```

Search reads the notes embedded in the CLI. Probe reruns their SQF checks against a live bridge and
prints the game build, mode and result. [Authoring guidelines](docs/knowledge-notes.md)

## Game data

```sh
aarma dump classes
aarma find rifleman --side west
aarma find --kind waypoint
aarma classes B_Soldier_F
aarma dump terrain
aarma terrain --type NameVillage
aarma terrain --near-xy-m [3500,5800] --radius-m 600
aarma dump functions
aarma functions BIS_fnc_findSafePos
```

`dump classes` needs the game open with the bridge. It reads every class of the loaded mods into
your cache directory in about two seconds. Nothing else writes game data, and none of it leaves
your machine. `find` searches class names and display names; `classes` shows one class with its
kind, side, faction and what it inherits. Both work with the game closed.

`dump terrain` reads the named places of the terrain the game has open, and `terrain` lists them
by name, type or distance from a point. Positions are meters east and north of the terrain's
south-west corner, with no height.

`dump functions` lists the game's script functions with the comment each file begins with, which is
where their parameters and return values are documented. `functions` shows one, or lists those
whose name contains a text. Only files that ship with the game are read: a mod's or a mission's
function is listed with `"header": "not_read"`.

Every answer starts with a `source`: the game version, a fingerprint of the modset and the date of
the dump, and how it compares with a game running now (`match`, `differs`, `unverified`,
`no_game_running` or `unavailable`). A dump that differs still answers, about the modset it was
made from. Run `dump classes` again after changing mods or updating the game. `--modset` picks a
dump by the start of its fingerprint.

## Check mission scripts

Install HEMTT and put `hemtt` on `PATH`. Both commands run on Windows and Linux.
[HEMTT installation instructions](https://hemtt.dev/installation/)

```sh
aarma check --all-lints path/to/mission
aarma check --corpus path/to/mission-collection
```

`check` copies mission files into a temporary project and checks `.sqf` files, Eden init fields,
and trigger expressions. HEMTT may download its own reference data. The output identifies the
HEMTT version and shows diagnostics at the mission paths or embedded fields they refer to.

Without a flag, `check` only runs rules that pass the project's admission tests. No rules have
qualified yet. `--all-lints` and `--corpus` run HEMTT's non-pedantic rules so their results can be
examined. They also look up the class of each object, logic entity and icon marker in the classes
dump (see "Game data"). `check` reports an incomplete result if parsing fails, a tool fails,
preprocessing could change an embedded script, or class names could not be checked: no dump, a dump
of other mods than the running game's, or a mission that needs addons the dump lacks. Exit codes are
0 for a clean run, 1 for findings, 2 for invalid arguments, and 3 for an incomplete check.

## Prior art

This project builds on ideas from
[AHC-Clan/Arma-MCP](https://github.com/AHC-Clan/Arma-MCP),
[GearUnclear/eden-mcp-bridge](https://github.com/GearUnclear/eden-mcp-bridge) and
[diaverso/Arma3-Eden-Editor-MCP-Server](https://github.com/diaverso/Arma3-Eden-Editor-MCP-Server).
The design document says what was learned from each.

## License

Apache License 2.0. See [LICENSE](LICENSE).

Arma 3 is a trademark of Bohemia Interactive. This project is not affiliated with or endorsed by
Bohemia Interactive.
