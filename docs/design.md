# Design

Status: draft, not yet built. Decisions that are settled live in `.fencil/`; this document explains
how the parts fit and what is still open.

## Goal

An AI coding agent, given a description of a single-player Arma 3 scenario, builds the mission,
runs it, and checks that it works, without a person relaying errors by hand.

Agents fail at this today for three reasons. Little SQF exists in public, so models invent commands
and classnames. A mission file that looks right can still fail when the game loads it. And the game
reports script errors in its own log and nowhere an agent normally looks, so an agent that cannot
read that log cannot tell that anything went wrong.

The project answers each one: a bridge into the running game for the real verdict, offline checks
for the fast one, and a knowledge base for what the model does not know.

## Scope

In scope: the Eden editor and single-player missions, on Windows, with BattlEye off.

Out of scope: multiplayer and dedicated servers (`single-player-only`), Zeus, mods as build
targets (HEMTT already serves mod authors), and Arma Reforger.

## The three parts

### 1. Live bridge

The bridge has four pieces.

| Piece | Runs | Does |
|---|---|---|
| Addon | inside the game, as SQF in a mod | Executes requests on the game's main thread, reads state back, reports results |
| Extension | inside the game, as a native library the addon calls | Moves bytes between the addon and the daemon. Has no other capability |
| Daemon | beside the game, in the user's desktop session | Starts and stops the game, owns the connection to it, reads the game log, captures the game window |
| Client | wherever the agent runs | A command-line program and an MCP server, both thin wrappers that send one request to the daemon |

The daemon exists because the connection to the game has to outlive any one command. The client is
separate so an agent on another machine can reach the game by running the client over ssh. The
project provides no network listener of its own.

Daemon and client are one program with three modes: daemon, command line, and MCP server over
stdio. The user starts the daemon in the foreground of their desktop session. It manages one game
and applies one change at a time. A Windows service, an installer and starting with the desktop
are deferred until the simple form proves insufficient.

### 2. Offline checks

Checks that read a mission folder and report defects in seconds, with no game running. The
candidates:

- SQF lints from [HEMTT](https://github.com/BrettMayson/HEMTT): wrong argument types for a command,
  undefined variables, unknown event handler names, wrong `format` argument counts, missing files.
- A structural check of `mission.sqm` and `description.ext`: the file parses, entity IDs are unique
  and below the ID counter, every classname exists in the catalog dumped from the game, every
  script, marker and variable a mission refers to exists.

A check ships only when it passes two tests. A corpus of missions known to work in the game produces
no findings. And each rule has a fixture mission that fails in the game in the way the rule says. A
check that reports errors which are not errors teaches agents to ignore it, so a rule that cannot
pass both tests is left out.

HEMTT is built for mods. Whether it lints a plain mission folder correctly is not yet known, and
its undefined-variable rule may misfire on globals that a mission defines in `mission.sqm` init
fields. Both need a test before we depend on it.

### 3. Knowledge base

Three kinds of knowledge, kept apart because they are trusted for different reasons.

**Reference**, from the Bohemia Interactive wiki. The repository contains a fetcher, not the content
(`wiki-fetched-not-shipped`). The wiki's
[terms](https://community.bistudio.com/wiki/Meta:General_disclaimer) let content be included in
other works only while those works "remain licensed non-commercial", which an open-source license
that permits commercial use does not satisfy.

For script commands the fetcher downloads [acemod/arma3-wiki](https://github.com/acemod/arma3-wiki),
which already parses the wiki into one YAML file per command (about 2,700, plus event handlers) with
syntax, argument and return types, and locality. HEMTT depends on the same dataset. It states no
license, so it is fetched to the user's machine like the wiki itself.

That dataset has no `BIS_fnc_*` functions, and the wiki's own API sits behind bot protection that
intermittently refuses scripted requests. Function reference therefore comes from the game: the
functions ship with the game as script files with documented headers, and the bridge can dump them
from the user's own install, which also makes them exact for the installed version.

**Game data**, dumped from the running game through the bridge, never written by hand: every
placeable class in the loaded modset with its display name, side, faction and editor category;
and per-terrain data such as named locations and roads. Each dump is keyed by a fingerprint of the
modset or terrain so a stale dump is detectable.

**Authored notes**: lessons that are in neither of the above, such as "Eden's position attribute is
height above terrain, not above sea level". A note enters only through a reviewed change that
follows the authoring guidelines (`authored-knowledge`). Each note states the game version it was
checked on and, where the claim can be shown by running script, carries a probe: a short SQF
snippet and the result it should produce. A command reruns every probe through the bridge, so
notes can be rechecked after a game update. The guidelines themselves are still to be written.

## What prior art taught us

We read the three existing Arma 3 bridges
([AHC-Clan/Arma-MCP](https://github.com/AHC-Clan/Arma-MCP),
[GearUnclear/eden-mcp-bridge](https://github.com/GearUnclear/eden-mcp-bridge),
[diaverso/Arma3-Eden-Editor-MCP-Server](https://github.com/diaverso/Arma3-Eden-Editor-MCP-Server))
and surveyed agent bridges for other engines and tools. Each lesson below shaped a rule in the
next section.

1. **A tool's success flag is not evidence.** Unity bridges have repeatedly reported success for
   edits that never took effect
   ([mcp-unity #68](https://github.com/CoderGamester/mcp-unity/issues/68),
   [Unity-MCP #334](https://github.com/IvanMurzak/Unity-MCP/issues/334),
   [unity-mcp #956](https://github.com/CoplayDev/unity-mcp/issues/956)), and the original Eden
   bridge returned the coordinates it was asked for, not the ones the engine held. eden-mcp-bridge
   fixed this by reading every attribute back after writing it.
2. **Agents reason about space from numbers, not pictures.** In
   [VeriWorld](https://arxiv.org/html/2611.30226), removing coordinates and leaving only images
   took one frontier model from 0.85 to 0.10. Screenshots are for judging how a scene looks.
3. **Checking the scene does not check the game.** A reported 1,344-call Unity level build passed
   every readback check and still had blocked paths and unreachable enemies, which a scripted
   playthrough found. Roblox's official server added a tool for running script in play mode for
   the same reason.
4. **Restore, do not repair.** The Factorio Learning Environment reports that agents continuing
   from a broken world state spiral into error correction, and that mistaken beliefs about game
   state were its most common error class.
5. **Curated knowledge helps and self-written knowledge does not.**
   [SkillsBench](https://arxiv.org/abs/2602.12670) measured about +16 points for curated skills and
   about zero for skills the agent wrote for itself.
6. **Long tool lists cost accuracy.** Epic's Unreal server returns four meta-tools until the agent
   asks for a toolset, and CoplayDev's Unity server enables only a core group by default. Both
   keep one run-script tool beside typed tools.
7. **Running arbitrary script is the main attack surface, and "localhost" is not authentication.**
   blender-mcp has a CVE for passing received code to `exec`
   ([CVE-2026-10688](https://nvd.nist.gov/vuln/detail/CVE-2026-10688)), and the MCP SDKs had
   DNS-rebinding CVEs for unauthenticated local HTTP servers
   ([CVE-2025-66416](https://nvd.nist.gov/vuln/detail/cve-2025-66416)). None of the Arma bridges
   authenticates the process at the other end of its pipe.
8. **Requests outlive the state they were written for.** Both Arma bridge families can apply a
   queued edit after a timeout, a mission change or a return from preview.
9. **Eden has quirks worth inheriting as tests.** Arma-MCP and eden-mcp-bridge record many: Eden
   stores waypoints that the runtime `waypoints` command does not return; `compile` does not strip
   comments; a `nil` result can mean success or a swallowed error; `mission.sqm` axes differ from
   SQF axes; saving during a preview can destroy the mission file.

## Design rules

**Trust**

- The bridge starts only when the daemon launched the game. The daemon passes a random secret and
  a pipe name to the game it starts. A game started any other way loads the addon and does
  nothing.
- The daemon creates the game pipe under a fresh name, as its first and only instance, restricted
  to the current Windows user and to local clients. On every connection each side proves it holds
  the secret, without sending it, before any request or game data crosses. An unproven peer is
  dropped and never replaces a live one.
- The secret reaches the extension through the game process's environment and stays there: it
  never appears in SQF, command-line arguments, the game log or any tool result.
- The client reaches the daemon over a second local pipe with the same restrictions. A client run
  from an ssh login is a different logon session from the desktop daemon, so the pipe admits the
  configured Windows account across its sessions, and the client verifies it has opened the real
  daemon before sending anything. How the client finds and verifies the daemon is settled in the
  first spike.
- No TCP or HTTP listener exists anywhere in the project. Remote use is the client run over ssh.
- The extension can move bytes over that one pipe. It cannot start processes, open URLs, touch the
  network, or write files.
- What the daemon may touch is fixed in local configuration: the game executable, its launch
  flags, profile and modset. It stops only the game process it started, reads only that launch's
  log, and captures only that process's window. If window capture fails it reports that; it never
  falls back to capturing the desktop.
- The addon checks before each request that the game is in Eden or a single-player mission, and
  shuts the bridge down if the game enters multiplayer.
- Typed operations carry data, never script. Writing script into a mission (an init field, a
  trigger expression, a script file) is a separate operation from changing an attribute. `exec`
  runs arbitrary SQF and is the full authority of the game's scripting; it is on only when local
  configuration enables it.
- Nothing updates itself or downloads code (`no-background-fetch`). The addon has no installer.
  Data fetches (the wiki) happen only in a command the user runs for that purpose.
- This protects against other users, other machines, and a second program talking to the game by
  accident. It does not protect against hostile code already running as the same Windows user,
  which can do anything the user can.
- Text that comes out of the game, a mod or the wiki is data. Tool output marks it as such, and
  no tool treats it as instruction.

**Truth**

- Every write returns what the engine holds afterward, beside what was asked for, and says whether
  they match. A write that cannot be read back says so.
- Spatial facts are returned as coordinates, with the coordinate frame named: above terrain, above
  sea level, or above the surface under the object.
- `exec` returns the value, the script errors the game logged while it ran, and optionally the
  result of a separate check expression, so a `nil` cannot pass for success. Errors are matched
  to a request by a marker and a log range, which is attribution, not proof: a mission's own
  scripts can log inside the same range. The result says so, and a test passes only on an explicit
  assertion, never on the absence of errors. Whether the game's `ScriptError` event gives a
  tighter signal is a spike.
- Every request carries an ID, the game-process and editor-session generation it was written for,
  and a deadline. The addon checks all three at the moment it would act and drops a request that
  fails any. Queues and message sizes are bounded.
- A request that timed out or lost its reply after work may have started is reported as
  indeterminate, not failed. The client never resends a change on a transport error; it reads
  state to find out what happened.

**Recovery**

- The agent never edits the user's mission in place. Work happens in a workspace directory on the
  Windows side holding a full copy of the mission, and script files edited elsewhere enter that
  copy through an explicit sync step, so the revision under test is always known.
- `save` runs only while Eden is in editing mode, and confirms the game reported a completed save
  and that the file on disk changed, before a checkpoint or preview may use it.
- `checkpoint` copies the saved mission. `restore` stages a checkpoint as a new copy, has Eden open
  it, confirms it opened, and only then retires the previous copy. A failed restore leaves the
  previous copy untouched.
- Agent guidance says to restore after a failed edit sequence, not to patch the result.
- One tool call is one undo step in Eden.

**Context**

- A small core toolset is listed by default. Further toolsets are listed on request.
- Scene reads are filtered and paged. No tool returns a whole mission by default.

**One definition**

- Each operation is defined once: name, arguments, result. The command line, the MCP tool, the
  wire message and the addon's dispatch table are generated from or checked against that
  definition. eden-mcp-bridge needs five coordinated edits to add an operation, and its Python and
  SQF sides can disagree about what the addon supports.
- The daemon and the addon exchange versions and capabilities when they connect, and refuse to
  work across a mismatch.

## Operations

First cut. Names are placeholders.

| Toolset | Operation | Purpose |
|---|---|---|
| core | `launch`, `stop`, `status` | Start the game into Eden or a mission, stop it, report what is running and whether the bridge is ready |
| core | `exec` | Run SQF; return value, logged errors, optional check |
| core | `wait` | Block until an SQF condition holds or a time limit passes |
| core | `log` | Read or search the game log from a cursor; list script errors since a point |
| core | `screenshot` | Capture the game's rendered frame |
| eden | `scene` | Read entities: filtered, paged, with positions, bounds and overlap findings |
| eden | `find` | Search the loaded modset's placeable assets by name |
| eden | `place`, `edit`, `delete` | Create and change entities by coordinates or relative to another entity; return measured results |
| eden | `group`, `waypoint` | Join units into groups, give groups routes, read routes back |
| eden | `look` | Point the editor camera at an entity or position, capture, restore the camera |
| eden | `sync`, `save`, `checkpoint`, `restore` | Bring edited script files into the workspace copy; persist the mission; copy it; reopen a copy |
| eden | `preview` | Start and end a single-player preview from the editor |
| test | `test` | Run a scenario test and return a verdict record |
| knowledge | `wiki`, `classes`, `terrain`, `notes` | Look up reference, game data and notes |
| offline | `check` | Run the offline checks on a mission folder |

A **scenario test** is a file beside the mission: setup script, a list of named assertions each
with an SQF condition and a time limit, and optional camera positions to capture. `test` loads the
mission, runs time acceleration where the scenario allows, and returns for each assertion whether
it passed, when, and the log range and captures as evidence. This is the play-mode probe from
lesson 3, and it is what "the scenario works" means in this project.

## Build order

0. **Spikes**, each answering one question before anything depends on the answer:
   - The authenticated launch, end to end: a client run over ssh asks the desktop daemon to start
     the game; the daemon starts the real game process, not a launcher that hands off to another;
     the extension reads the secret on its first call; both sides prove themselves; a request
     round-trips; the game shuts down cleanly. Also: a game launched by hand stays inert, a wrong
     secret is refused, and blocked I/O can be cancelled. This spike is also what chooses the
     extension's language (see open questions), since the launch path constrains it.
   - Whether the `ScriptError` event reports errors in Eden and in a preview, tested with one
     real error and one legitimate `nil`.
   - Whether HEMTT lints a mission folder without false findings.
1. **One warm lap**, driven from the command line over ssh on a tiny fixture mission: change an
   attribute, read it back, save, preview that exact revision, check one named condition and its
   log range, and return to the editor without restarting the game. Repeat it, and record cold
   and warm timings. Game speed stays normal; wall-clock deadlines are recorded separately from
   simulation time. This is the milestone that shows the loop is fast enough to be worth the
   rest. The trust and recovery rules are in place from its first commit.
2. **Eden**: the full read, place, edit, group and waypoint operations, then the MCP wrapper.
3. **Scenario tests.**
4. **Knowledge**: wiki fetcher and index, class and terrain dumps, notes with probes.
5. **Offline checks**, each admitted by the corpus test.

Steps 4 and 5 do not depend on 2 and 3 and can be built alongside them. The command-reference
fetcher depends on nothing and can start at once.

## Open questions

- **Implementation languages.** Proposed: Go for the daemon and client, giving one static binary
  with a small dependency tree. For the extension the choice is Go built as a C shared library,
  Rust with [arma-rs](https://github.com/BrettMayson/arma-rs), or a few hundred lines of C++.
  The extension is the piece that runs inside the game, so the test is which option is smallest
  to review and loads and shuts down cleanly. Undecided until the spike.
- **License.** Proposed: MIT, matching the two licensed bridges we may borrow from.
- **How releases are built**, so a user can check that a binary matches a commit.
- **The wire format.** One checked schema for operations, with shared test fixtures that both the
  Go side and the SQF side must pass; the extension carries opaque bounded frames and does not
  parse them. Whether generated types (protobuf) are worth adding is open.
- **Where the client talks MCP.** An MCP server over stdio run through ssh is the plan; whether
  agents do better with MCP tools or with the command line plus a skill file is unsettled in
  published measurements, so both are kept thin and equal.
- **Time acceleration in tests.** Which scenario behavior changes under `setAccTime` is unknown.
