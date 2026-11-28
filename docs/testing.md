# Testing

The project is built mostly by agents, so the tests decide what ships. A change is done when the
suite says so, not when a person has looked at it. This document says what the suite is made of
and the rules that keep it worth trusting.

## Local gate

Run `./dev` from the repository root before committing. It builds all Go packages, runs `go vet`,
and runs the test suite. It checks the generated SQF protocol header, lints the addon with
`hemtt check -e` when HEMTT is installed, and builds the Windows DLL when mingw-w64 is installed.
The gate prints a skip for a missing tool. HEMTT may download its own reference data. On a fresh
checkout, run `go mod download` to prime the Go module cache. The Go component tests use local
fixtures and need no game or network.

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

These tests cover the wire protocol, chunking, deadlines and stale-request rejection, the
indeterminate-outcome rule, log cursors and error extraction, workspace copy, save verification
and restore, and every command's output.

For live commands the snapshots drive Ra through `cli.Run` with the real Go protocol and
extension and an in-memory pipe. Tests create a fresh fake game and control both its frame
delivery and the clock. The fake uses scripted evaluations with outputs the test can observe
through another CLI command.

### Conformance cases

[The conformance cases](../internal/bridge/conformance/cases.json) record an engine action or
wire request and its expected result. The Go runner drives the fake game through the real
extension for these cases. Wire cases can negotiate a hello, override a field in the action,
change generation, reconnect, advance the clock, and check the resulting reply. The data also
retains observations made with a spike or codec probe, with the game version and expected
observation. The fake runner skips those observations until it models the corresponding
behavior.

Run `go test ./internal/bridge/conformance -v` to see the individual results. Reuse the wire
cases against the production addon in the game. This is especially important for version,
mode, deadline, connection, and generation checks, since the component suite executes a
fake addon. When the game behaves differently, add the observation as a conformance case
before changing the fake and the code that relies on it.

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

It cannot run on hosted CI, which has neither the game nor a graphics card.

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
