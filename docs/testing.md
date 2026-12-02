# Testing

The project is built mostly by agents, so the tests decide what ships. A change is done when the
suite says so, not when a person has looked at it. This document says what the suite is made of
and the rules that keep it worth trusting.

## Local gate

Run `./dev` from the repository root before committing. It is a [Rad](https://amterp.dev/rad/)
script, so `rad` must be on `PATH`. Install the version CI uses, pinned in
`scripts/build-toolchain`, with the Go below:
`(. scripts/build-toolchain && go install "github.com/amterp/rad@$rad_version")`, then put
`$(go env GOPATH)/bin` on `PATH`. On Windows, run the gate from Git Bash after `export SHELL`,
because its commands are written for `sh`. The gate builds all Go packages, runs `go vet`, and
runs the test suite. It checks the generated SQF protocol header, lints the addon with
`hemtt check -e` when HEMTT is installed, and builds the Windows DLL when mingw-w64 is installed.
The gate requires the exact Go version in `go.mod` on `PATH` and disables automatic toolchain
downloads. Install that version from [Go downloads](https://go.dev/dl/) and put its `bin` directory
first on `PATH`. On a fresh checkout, run `go mod download` to prime the Go module cache. The Go
component tests use local fixtures and need no game or network. The gate prints a skip for missing
HEMTT or mingw-w64. HEMTT may download its own reference data.

GitHub Actions runs the full gate on Linux with pinned HEMTT and MinGW-w64. Windows runs
`./dev --go-only` with native Go, which also exercises the real Windows named pipe. The
redirector test skips when the Windows network redirector cannot reach the pipe. Both jobs use
the Go version in `go.mod`.

CLI tests run through the argument parser and compare stdout, stderr and the exit code against
snapshots. To accept a changed snapshot, run `go test ./internal/cli -update=<file-name>` and
review the diff.

To exercise the installed linter, run `AARMA_REAL_HEMTT=1 go test ./internal/cli -run TestRealHEMTT`.
HEMTT may download its own reference data. The local gate uses a fake process runner to check
how the CLI stages missions and reports results.

## Speed comes first

The suite exists so that changes ship quickly without a person checking them. A test earns its
place by catching something that would otherwise reach the game or mislead an agent. A test that
cannot fail for a reason anyone cares about is a cost: it slows the gate and has to be rewritten
with every refactor.

- The component tests finish in seconds. If the full local gate passes a minute, that is a defect
  to fix before adding more tests.
- Test behavior at the command boundary, where one test covers the parsing, the protocol and the
  output together. Do not also unit-test each layer underneath unless it has logic that is hard
  to reach from outside, such as geometry.
- The fake game grows with the code. It models a piece of engine behavior when a command first
  depends on that piece, not before.
- Spikes are exempt. A spike answers a question and is thrown away; what it learns about the
  engine is kept as conformance cases.
- No coverage target. Nobody is asked to raise a number.

## What makes this project hard to test

Half of it runs inside a game that cannot run in CI. The addon is SQF, which only the game engine
executes, and the engine behavior the bridge depends on is partly undocumented. So the suite has
two halves: one that runs anywhere in seconds with the game replaced by a fake, and one that runs
against the real game on a Windows machine. A shared set of cases keeps the fake honest.

## The shape of the suite

| Suite | Runs | Needs | Answers |
|---|---|---|---|
| Component tests | every change, in CI and locally, in seconds | nothing | Does our code do what we intend, given the game behaves as we believe? |
| Addon lint | every change | HEMTT | Is our own SQF free of the defects a linter can see? |
| Conformance cases | both halves | fake game, or real game | Does the fake game behave like the real one? |
| Game suite | occasionally: at a milestone, after a game update, when the fake game is in doubt | Windows, Arma 3, a desktop session | Does the game still behave as the fake game says? |

### Component tests

The real CLI code and the real extension code are wired together in one test process. Only the
edges to the outside world are replaced:

| Edge | Fake |
|---|---|
| The game engine and addon | A fake game: it calls the extension's entry points as the engine does, delivers callbacks frame by frame, and answers requests as the addon would |
| The pipe | An in-memory connection. Tests on Windows also run over a real named pipe |
| The clock | Injected, advanced by the test |
| The filesystem | A temporary directory per test, holding fixture log files and mission workspaces |
| Starting and stopping the game | A fake launcher that records what was asked |

The fake game keeps the engine's contract, because the bugs worth catching live there: a reply
buffer of 20,480 bytes, a queue of 100 callbacks that refuses more when it is full, callbacks
that stay queued while no handler runs, a callback that is accepted and then lost at a change of
state, a paused game that still runs frames and answers while mission time and `sleep` stand
still, a script error that ends the code that would have replied, an undefined variable read in
unscheduled code that raises no error, and handlers that stop when a preview starts. The fake
can also stop delivering frames, to exercise a bridge that stops answering.
The design document's "What the engine does" lists what was measured. A test advances frames
explicitly; nothing sleeps.

The fake records a playthrough only when a test asks, with `Record`: it then writes through the
same writer the extension uses, without the writer's goroutine, so the suites that run under
`synctest` are unaffected. A test that records closes the recording before it ends
(`StopRecording`), because Windows does not let an open file's directory be removed. The reader
and the timeline are tested on hand-written recordings in `internal/playthrough/testdata`. A
recording made by the game is the user's data and never becomes a fixture.

These tests cover the wire protocol, chunking, deadlines and stale-request rejection, the
indeterminate-outcome rule, log cursors and error extraction, workspace copy, save verification
and restore, and every command's output.

For live commands the snapshots drive Ra through `cli.Run` with the real Go protocol and
extension and an in-memory pipe. Tests create a fresh fake game and control both its frame
delivery and the clock. The fake uses scripted evaluations with outputs the test can observe
through another CLI command.

### Conformance cases

[The conformance cases](../internal/bridge/conformance/cases.json) record an engine action or
wire request and its expected result. Wire cases can negotiate a hello, override a field in the
action, change generation, reconnect, let time pass, and check the resulting reply, including the
byte offset of a script error. A wire case can also name a typed operation in place of `exec`,
give its request fields, and check reply fields for a value, for one being greater than another,
or for two differing; the reply is first decoded as the client decodes it, so a field the addon
left out or added fails the case. A typed check can address an object key or array index
with a dotted reply field path. A case can run follow-up requests on its own fixture mission.
Each step uses a fresh hello and the suite checks admission again. The deletion case can then
call undo and read the restored entity. The data also retains observations made by hand or with a probe,
with the game version and what was seen. No runner executes an observation until it has been
written as an engine or wire case.

The steps of a wire case are defined once, in `conformance.RunWire`, against an interface for the
bridge under test. The fake game's test implements that interface with its frame counter and test
clock, and the game suite implements it over the real pipe, so a case cannot mean one thing to
the fake and another to the game. This matters most for the version, mode, deadline, connection
and generation checks, which the component tests run against a fake addon.

Run `go test ./internal/bridge/conformance -v` to see the individual results. When the game
behaves differently, add the observation as a conformance case before changing the fake and the
code that relies on it.

On Windows, `go test ./internal/bridge/client -run TestWindowsPipe -v` exercises the real
named pipe with no game. It covers same-user connection, owner mismatch, remote refusal,
server collision, canceled reads, and reuse of the listener.

### Game suite

The game suite is not a gate. Starting the game is slow and a real game is a flaky test subject,
so everyday changes ship on the component tests alone. The game suite's job is to observe: it
tells us how the game responds and what it offers, and what it finds goes into the fake game and
the conformance cases, which is where the confidence for the next hundred changes comes from.

It is one command an agent can run with nobody at the desk: start the game, wait for the bridge,
run the conformance cases and the scenario fixtures, write a verdict file, stop the game. It is
run when there is a reason: a milestone, a game update, a new kind of engine interaction, or a
suspicion that the fake game has drifted. When the machine has no desktop session or Steam is not
running, it says exactly that and exits; it never reports a pass it did not earn.

When it starts the game itself, it also runs [the warm lap](lap.md) twice through the commands
an agent would use, on a workspace it makes from the fixture mission, and then restores the first
lap's checkpoint. The lap runs after the conformance cases, because a sync or a restore reopens
the mission under another name. Each step's result and time are in the verdict file under `lap`.
A failed step fails the verdict; a time never does. The component tests run the same lap against
the fake game, whose mission folder behaves as the game's was measured to.

It cannot run on hosted CI, which has neither the game nor a graphics card.

To run it, build everything the game needs into one directory on the Windows disk, outside the
game's install directory, and run the suite from there. The build needs `hemtt` and the mingw-w64
C compiler, and works from Linux or WSL:

```
scripts/build-windows <output-directory>
<output-directory>/aarma.exe game-suite
```

The directory then holds `aarma.exe`, the mod as `@aarma` (the extension and the addon's PBO),
and the fixture mission `missions/conformance.VR`. `launch` and `game-suite` look for the mod
there by default. Unless `--mission` names another mission, `game-suite` copies the fixture to a
new temporary directory, opens the copy, and removes it afterward. Cases marked `own_mission`
change or save the open mission, send a request that would if the addon wrongly admitted it, or
expect the fixture's contents. They run only when the suite made the copy and Eden confirms it has
that folder open, which it asks again before each such case; with `--mission` or `--attach` they
are `not_applicable`, so the suite never edits or saves a mission it did not make. A case marked `fake_only` gives the reason it cannot be
set up in the game and is `not_applicable` there. The suite
loads only that mod and uses the CLI's own profile directory. Building into the same directory
again replaces the fixture's files and leaves anything else saved beside them.

The suite starts the game with `launch`'s code, so it refuses in the same words when nobody is
logged on at the desktop, Steam is not running there, or a game is already running. It moves the
game between the editor, a preview and the debriefing with the same typed operations and waits as
`aarma preview` (`internal/bridge/drive`), runs each case, and stops the
game it started, also when the bridge never answered. `--attach` runs the cases against a game
that is already open in Eden and neither starts nor stops it.

After the laps and the restore, a step runs one scenario test through `aarma test`
on the suite's workspace: the fixture's player is alive in a preview at four times speed and
stays alive. The step passes only on a `pass` verdict with `revision_ran: confirmed`, and its
detail gives the verdict and the counts. The test file and its verdict go in the run's scratch
directory, outside the workspace root. The step after it, `scenario_recording`, reads the
playthrough recording the verdict names: every line parses, its origin is a bridge preview, and
it runs from a player sample through the bridge ending the mission to its close. Beyond that
one test, `aarma test` is tested against the
fake game (`internal/cli/scenario_test.go`): each case holds a test file and lines that script
the fake mission, such as when a condition turns true or when the game pauses, and snapshots the
summary, the whole verdict record and the game's final state.

The verdict file (`game-suite-verdict.json` in the current directory, or `--verdict`) is written
in every outcome and lists every case:

| Case result | Meaning |
|---|---|
| `pass`, `fail` | The case ran in the game. A failure carries what differed. |
| `not_applicable` | The case cannot run against the production build, with the reason: it needs a probe extension, it is an observation with no executable form, it needs a state reached only from the main menu, or it changes the game's state while holding the bridge's one connection. |
| `not_run` | The case could have run and did not. |

| Verdict | Exit | Meaning |
|---|---|---|
| `pass` | 0 | At least one case passed, none failed, and none that could run was skipped. |
| `fail` | 1 | At least one case failed. |
| `incomplete` | 3 | Nothing failed, and a case that could run did not, or no case passed. |
| `could_not_run` | 3 | The game or its bridge never came up. `reason` says why. |

A case that passes on the fake and fails in the game means the fake is wrong: fix the fake first,
then what relied on it (rule 9).

### Generated missions

`aarma workspace new` writes a mission that Eden opens and previews. Offline, a test requires it to
have the fixture mission's classes, keys and values, less the fixture's other three units. In
game version 2.22.154089 every step of the game check below passed on VR and Stratis, and Eden's
save changed only formatting and editor details (a conformance observation lists them). The game
check is one command, run from WSL beside a build from `scripts/build-windows`:

```
scripts/check-new-mission <output-directory>/aarma.exe
```

For VR and Stratis it makes a workspace with `workspace new`, launches it, checks that Eden holds
one `B_Soldier_F` within half a meter of the ground, and runs `aarma test` to confirm the soldier
is the player on the named terrain. `test` saves the mission first, so the script then runs
`aarma check --all-lints` on Eden's save and prints a diff between the generated `mission.sqm` and
the saved one. The diff is for a person to read: it shows what Eden adds or rewrites, which is how
the format is learned. The check uses a Linux build of the CLI and the HEMTT that
`scripts/build-windows` already needs. Give `world=east,north,height` arguments to try other
terrains; the height is above sea level.

The script stops only the game its own `launch` reported starting, by process ID, so a game that
was already running is left alone. It is not part of `game-suite` because it needs one launch per
terrain, and the suite's cases expect the fixture's contents.

### Recipes

A [recipe](knowledge-notes.md#write-a-recipe) is proven by its own scenario test in the game,
which no component test can stand in for: the fake game runs no game function. One command
checks them, run from WSL beside a build from `scripts/build-windows`:

```
scripts/check-recipes --offline
scripts/check-recipes <output-directory>/aarma.exe [id ...]
```

`--offline` validates and lints every recipe's test and checks its files inside the mission
`workspace new` writes, without the game. The second form does that first and stops there on a
finding. It then makes one workspace on VR, launches it once, and for each recipe restores the
empty mission, syncs the recipe's files and runs each of its tests (`test.yaml` and every
`test-<word>.yaml`), restoring and syncing again before each. A recipe passes when every test
gives a `pass` verdict whose `log.script_errors` has a count of 0 and is complete; that range
starts before the preview does, so it covers `init.sqf`. The restore means no test sees another
recipe's files or another test's preview.

For `script-music`, the checker also reads the playthrough named by the verdict. It requires one
start and one stop for the same track, in that order. Each event's mission time must be within
0.1 seconds of the test's own callback marker.

Before the first recipe the script runs two checks of the checker, and stops unless both hold.
A mission whose `init.sqf` has an error must give a verdict that counts it. The ending recipe's
mission, which wins, must give `fail` under a test that asserts its loss, so that a pass of an
ending assertion is known to depend on which ending the game reported.

The `script-player-death` recipe rests on these measurements, made in game 2.22.154089 in a preview
of the one-soldier mission with no respawn settings: after `player setDamage 1` the mission kept
running with the player dead, the engine's `missionEnd` read `["KILLED", false, false]`, and about
3.6 seconds later the game opened its mission-failed screen (display 58). `failMission` called
after that did fail the mission: `missionEnd` then read the ending's name with its failed flag set.
No debriefing followed, because a failed mission shows none in a preview: the game stays on that
screen, which an earlier reading of this took for a mission that never ended. Closing the screen
returns the game to the editor, and that is how `aarma preview end` and `aarma test` end such a
preview. The note `player-death-holds-preview` and the conformance cases for `mission_ending`
record this. `failMission` called in the player's `Killed` handler failed the mission at once,
which is what the recipe does: the test read the failure at its first poll after the death.
`BIS_fnc_endMission` with `false`, spawned from the same handler, did not: the mission was still
running 34 seconds of mission time after the death, with no script error in the log.

The script prints each passing recipe's file digest and the game version, which are what a
recipe's `proof` records. It stops only the game its own launch started, also when it fails
midway, and keeps every verdict and logged error in a folder beside the build.

## Rules

1. **Keep SQF thin.** SQF cannot be tested without the game, so anything that can be decided
   outside the game is decided in Go: resolving "beside" and "on top of" into coordinates,
   validating arguments, paging, comparing what was asked with what was read back. An addon
   function makes engine calls and returns what the engine said.
2. **Every engine-dependent seam is an injected interface.** Clock, pipe, filesystem, process
   launch and request-ID generation are passed in. Production code never reads the wall clock or
   starts a process directly.
3. **A fresh world per test.** Each test builds its own CLI, extension and fake game and throws
   them away. No state is shared between tests.
4. **Assert on what comes out.** Tests check command output, replies on the wire and files on
   disk. They do not reach into internals.
5. **Test the failures that would make an agent believe something false.** A lost reply, a paused
   game, a request that arrives after a preview started, a save that did not happen, a restore
   that fails halfway. Each gets its test when the code that handles it is written. Failures that
   only produce a clear error need no more than the one test that shows the error.
6. **No waiting on the wall clock.** Component tests advance frames and the injected clock. The
   game suite waits on named conditions with a time limit and reports which one timed out.
7. **Local only.** The component tests pass with no network. Nothing fetched from the wiki is
   committed, so reference-index tests use small hand-written files in the dataset's format.
8. **Command output is snapshot-tested.** Agents read the CLI's text, so a change to it is a
   change to the interface and must show up in a diff.
9. **A bug gets a test that fails first.** For a bug found in the game, that test is a
   conformance case.

## What still needs a person

- Judging whether a scenario looks right. Screenshots are captured as evidence; no test asserts on
  them.
- Keeping one Windows machine with the game logged in to a desktop session, so the game suite can
  run unattended.
- Decisions.
