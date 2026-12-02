# agentic-arma

Tools that let an AI coding agent build single-player Arma 3 scenarios and check that they work.

An agent drives the game's Eden editor through one CLI, `aarma`: it copies or starts a mission,
places and edits entities, saves, previews the mission, asserts what must happen in it, and reads
the game's log. A mod loaded in the game carries the requests. Offline checks and lookups of the
game's own data run without it. [docs/design.md](docs/design.md) describes how the parts fit
together.

Run `aarma guide` for the scenario workflow, or read the [agent guide](docs/agent-guide.md).
Both [release archives](docs/releases.md) include a skill you can install in an agent harness.

## What works today

Each row has run in the real game, Arma 3 version 2.22.154089 on Windows, unless it says
otherwise. The linked page has the measurement.

| What | Commands | Shown by |
| --- | --- | --- |
| Start, list and stop games, with the bridge ready in Eden | `launch`, `games`, `status`, `stop` | [The warm lap](docs/lap.md) |
| Run SQF and wait for a condition, with the script errors it raised | `exec`, `wait` | [Design: script errors](docs/design.md#script-errors) |
| Work on copies of a mission, never the original; save, sync scripts, checkpoint, restore, prune | `workspace`, `save`, `sync`, `checkpoint`, `restore` | [The warm lap](docs/lap.md): one lap in 7.3 to 9.4 seconds |
| Start a mission from nothing: one playable soldier on a named terrain | `workspace new` | VR and Stratis ([testing](docs/testing.md#generated-missions)) |
| Read Eden's scene and place, edit, delete, group and route entities, each write read back | `scene`, `place`, `edit`, `delete`, `group`, `waypoint` | [Design: Eden entities](docs/design.md#the-laps-operations-in-the-game) |
| Preview the saved revision, and say which revision ran | `preview` | [The warm lap](docs/lap.md) |
| Run a scenario test and get a verdict, with the script errors logged during it | `test` | Passing tests at four times speed, and a test that must fail failing ([scenario tests](docs/scenario-tests.md#what-has-not-been-checked)); unjudged runs on the fake game only |
| Assert that the mission ends as a named ending, as a win or a loss | `test` | A win, a loss and a wrong-ending control ([scenario tests](docs/scenario-tests.md#assert-how-the-mission-ends)) |
| Look up the modset's classes, a terrain's named places, functions, editor modules and music | `dump`, `find`, `classes`, `terrain`, `functions`, `modules`, `music` | [Design: game data](docs/design.md#game-data-in-the-game) |
| Read the game's log and its script errors | `log` | [The warm lap](docs/lap.md) |
| Record every preview and single-player mission, with what the player typed as feedback, and read it back later | `playthrough` | Recorded and read back in previews; the feedback box opened by script, not yet by a key press ([design](docs/design.md#playthrough-recording-in-the-game)) |
| Follow a mission while a person plays it, answer their requests and speak in it as a unit or a headquarters | `playthrough watch`, `say`, `exec` | Run in previews with messages typed by script; how the lines look on screen is not yet checked by a person ([design](docs/design.md#playthrough-recording-in-the-game)) |
| Capture the rendered frame or take a still from another angle during play | `screenshot` | [The warm lap](docs/lap.md) |
| Check a mission folder's structure and scripts offline | `check` | Component tests; its rules await game and corpus verification |
| Search a local index of the wiki's command reference, and reviewed notes | `wiki`, `notes` | Offline; `wiki fetch` downloads the index when you run it |
| Copy reviewed scripts for tasks, endings, reactions, spoken dialogue and music | `notes show`, `notes search` | Thirteen of fifteen proven by a scenario test with a clean log ([testing](docs/testing.md#recipes)) |
| Make spoken dialogue with subtitles from a local speech engine or your own program, and install it in a mission | `voice`, `sync` | How the game plays it, in a preview ([probe cases](internal/bridge/conformance/cases.json)); the proven `script-dialogue` recipe. Nobody has listened to it in the game yet |
| Configure triggers and tie them to units and waypoints | `trigger`, `connect`, `connections` | Fired, and held a waypoint, in a preview (`aarma game-suite`) |
| Set who the player is, which units are playable, and any other attribute an entity has | `player`, `playable`, `attributes`, `edit` | The roles and an init seen in a preview (`aarma game-suite`) |
| Set the mission's date, time and weather | `mission` | Read back in a preview (`aarma game-suite`) |
| Place a vehicle with its crew | `place --crewed` | A driver in a preview; other units are seated by init (`aarma game-suite`) |

## What version one leaves out

- A picture of the mission or a visualizer, camera captures, and a `look` command.
- Writing mission content as text. `workspace new` writes only a seed mission with one soldier;
  everything else is placed through Eden.
- Standalone single-player outside the editor. Every run is an Eden preview.
- Roads, terrain heights and buildings in the game-data lookups. Read them with an `exec` probe.
- A settled revision for a mission Eden opened outside `launch --workspace`, `open`, `sync`
  or `restore`. Eden's first save after a load can change the mission once with nothing edited,
  and these commands make that save after a load
  ([scenario tests](docs/scenario-tests.md#what-the-record-says-about-the-mission)).
- Lip movement for spoken lines, and speech made while a mission runs. `voice build` makes every
  line beforehand.
- Multiplayer and dedicated servers, which are out of scope for good.

## What it does on your machine

- **No network listener.** The game side listens on one local named pipe that only your Windows
  user can open. Remote use is the CLI run over SSH on the game machine.
- **The in-game extension moves bytes** over that pipe and appends playthrough recordings to
  `aarma\playthroughs` under your Local AppData. It cannot start programs, open URLs or use the
  network. It names the recording files itself and never reads, renames or deletes a file.
- **It runs script an agent sends**, in your game, so it serves only Eden and single-player and
  disconnects in multiplayer. `aarma launch` starts the game's own executable, which runs without
  BattlEye.
- **Nothing updates itself.** The only downloads are `aarma wiki fetch` and `aarma voice fetch`,
  which you run, and HEMTT's own reference data when you lint with it. `voice fetch` is the one
  that downloads code: the speech engine, at a version and SHA-256 pinned in the CLI.
- **It works on copies.** Workspaces hold full copies of a mission under Local AppData; your
  original mission folder is never edited.
- **Your preferences for how missions are made** live in `aarma\preferences.md` under Local
  AppData, a Markdown file you can edit. Agents read it with `aarma preferences` and add to it
  when you state a preference. It is never written into a repository.
- **To start or stop the game** it registers one scheduled task with no trigger, runs it once in
  your desktop session, and deletes it.
- **Game data stays on your machine**, in your user cache. The only game files the addon reads
  are function files shipped with the game.

The [design's Trust rules](docs/design.md#design-rules) give each rule and why.

## From a release archive to a verified lap

You need Windows with 64-bit Arma 3, logged in at the desktop with Steam running, and the game
closed: `launch` refuses while one is running. Every command below is the Windows binary,
`aarma.exe`, run as that user in a Bash-compatible shell such as Git Bash, or from WSL. The
examples quote arguments the Bash way; `cmd.exe` keeps single quotes.

1. Download `aarma-vX.Y.Z-windows-amd64.tar.gz` and `SHA256SUMS` from
   [GitHub Releases](https://github.com/amterp/agentic-arma/releases). In PowerShell,
   `Get-FileHash -Algorithm SHA256 <archive>` must print the archive's line in `SHA256SUMS`;
   [docs/releases.md](docs/releases.md#check-the-download) has the Linux check.
2. Extract it into its own directory and keep `@aarma` beside `aarma.exe`; `launch` loads the
   mod from there. Put that directory on `PATH`. If `launch` cannot find the game, pass
   `--game-dir` with its install directory.
3. Start a mission and open it in Eden. `workspace new` prints the copy's `mission_path`, and
   `launch` waits until it prints `stage: bridge ready`.

   ```sh
   aarma workspace new demo VR
   aarma launch --workspace demo
   aarma status
   ```

   `status` should report `mode: eden`.
4. Look up a class and place it beside the soldier `workspace new` put at `[4000,4000]`. `find`
   lists `class_name` values to place; `place` reports `match: true` and, in `held` and
   `position_delta_m`, where Eden put it. Positions are `[east,north,height above terrain]`.

   ```sh
   aarma dump classes
   aarma find helipad --kind object
   aarma place Land_HelipadEmpty_F '[4010,4000,0]' --workspace demo
   ```

5. Save, preview the saved revision, check one condition, and return to Eden. `save` reports
   `outcome: saved`; `preview start` reports `revision_ran: confirmed` when the preview runs what
   the file holds; `wait` reports `outcome: held` once the condition is true.

   ```sh
   aarma save --workspace demo
   aarma preview start --workspace demo
   aarma wait 'alive player'
   aarma preview end
   aarma stop
   ```

To hand the work to an agent, copy `skills/aarma` from the archive into a skills directory your
harness reads, and put the extracted directory on its `PATH` so `@aarma` stays beside `aarma.exe`.
Run `aarma wiki fetch` once so the agent can look up the game's script commands offline; it
downloads the command index and nothing else, and the guide tells the agent not to fetch it itself.
An agent that runs commands from WSL through Antigravity's `agy` must run `aarma.exe` with
`< /dev/null`: with `agy`'s terminal as its input, the Windows program never starts.
Then give the agent the scenario in one line. The agent reads `aarma guide`.
[docs/releases.md](docs/releases.md) covers the Linux archive, which runs the guide, offline checks
and lookups.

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

When Eden is already running, use `aarma open demo` to load that workspace in place. Return
to Eden when the current playthrough is over and save any edits you want to keep first.

The workspace holds a full copy under `%LOCALAPPDATA%/aarma/workspaces`. Pass `--workspace-root`
to use a different directory. The commands print the mission path and a SHA-256 digest of the
files in it. Use `aarma workspace list` and `aarma checkpoint list demo` to find copies. A
checkpoint captures what Eden already saved to disk.

Sync makes a new copy of the workspace's mission with one batch of files installed, and selects
it: the mission path it prints is a new one, and the earlier copy stays as it was. Omit the file
names to install every script and include file (`.sqf`, `.sqs`, `.fsm`, `.hpp`, `.inc`,
`description.ext`), sound (`.ogg`, `.wss`, `.wav`) and conversation file (`.bikb`) under the
source directory.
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
the game exits. Prune checks for junctions in aarma's default and play profiles, the managed
profile from its latest launch, and, for links named `aarma-`, the missions folders of your own
profile. Junctions left in older custom profiles may need manual cleanup.

`aarma launch` opens a workspace by name or by its active mission path. To look at a mission
outside the workspace root, pass `--allow-original-mission` with its path.

To play a scenario yourself, add `--play`. The game starts as it does from Steam: on your own
Arma 3 profile, with your key bindings, difficulty and video settings, in the display mode that
profile holds instead of a 1024x768 window. `sync`, `restore`, `screenshot`, `log` and `test` work
as usual. A sync or restore links its new copy from your profile's missions folder
(`Documents\Arma 3\missions`) under a name starting with `aarma-`, and `workspace prune` removes
that link with its copy. The link to the copy a workspace has selected stays, and is listed in
Eden's scenarios, until another copy is selected and prune removes this one. aarma writes nothing
else to your profile.

The game sets a profile's aspect ratio and interface size for the monitor it was created on, so a
profile made on another monitor can draw its interface in a box in the middle of the screen. Once
the bridge answers, `launch --play` compares the profile's aspect ratio with the screen's and
prints a warning when they differ by more than 1%. Set Aspect Ratio to Auto, and Interface Size to
taste, in the game's Options > Video to fix it; the profile keeps them.

To keep aarma out of your profile, add `--play-profile` as well. The game then uses
`%LOCALAPPDATA%/aarma/play-profile`, a profile aarma keeps for playing, which starts in exclusive
full screen at the monitor's resolution. Agent launches without `--play` stay windowed and keep
aarma's own profile, because the game fixes a profile's aspect ratio and interface size for the
window it first ran in.

```sh
aarma launch --play --workspace demo
```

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
logic, or marker. Vehicles are placed empty unless you add `--crewed`. Placing a unit can also
create a group. A waypoint's type is found whatever its case and reads back as the game spells it,
such as `Move`.

Add `--workspace <name>` to `place`, `edit`, `delete`, `group`, `trigger`, `connect`, `player`, `playable`,
`mission` or `waypoint add`, and the game refuses the write unless Eden still has that workspace's
selected mission open.

`trigger <id>` configures a placed trigger: its area, who activates it, its condition, the code
it runs on activation and deactivation, whether it repeats, and its timer. Without flags it shows
the trigger. `attributes <id> <name>...` reads attributes without writing.

```sh
aarma place EmptyDetector '[4250,4200,0]' --kind trigger
aarma trigger 8 --size-m '[20,30]' --activation west --condition this --on-activation 'zed_fired = true;'
aarma trigger 8
aarma attributes 1 name init
```

`connect` joins entities: `trigger-owner` makes one unit or group a trigger's owner,
`waypoint-activation` makes waypoints wait for a trigger, and `sync` synchronizes objects, logic,
triggers and waypoints. `connections <id>` lists what an entity is joined to.

```sh
aarma connect trigger-owner 8 1
aarma connect waypoint-activation 8 9
aarma connections 8
```

`player <unit-id>` makes a unit the player and `playable <unit-id>...` makes units ones the
player can switch to; `player` alone shows both. `attributes <id>` with no names lists every
attribute the loaded game defines for the entity, a module's own included, so a name for `edit`
need not be guessed.

`place --crewed` places a vehicle with its crew seated, each crew member an entity of its own.
A unit that already exists is seated by its init, such as `this moveInCargo zed_car;`.

`mission` shows the mission's date, time of day and weather, and sets them:
`aarma mission --date 2035-06-24 --time 05:30 --overcast 0.6 --rain 0.3`.

The engine checks none of this. It reports success for a value it then replaces with its own, so
`trigger` refuses a malformed value before sending and reports what the engine holds afterward.
A trigger's code is stored as text and first runs when the mission does. In the real game a
trigger configured this way fired in a preview, and two that should not have fired did not. A
unit stayed at a waypoint tied to a trigger until the trigger activated, and an owned trigger
fired for its owner and not for another unit of the same side standing in it. The player was the
unit named, a playable unit could be switched to, an init ran, the date, time, overcast, fog
and rain were the ones set, a vehicle placed with crew had its driver, and a unit's init seated it
as a passenger
(`aarma game-suite`, Arma 3 2.22.154089).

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
has the format and the rules, and what has run in the game.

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

### Read a playthrough

While the addon is loaded, the game records every preview and single-player mission to
`%LOCALAPPDATA%\aarma\playthroughs`, with nothing to switch on. In a mission, press the key bound
to Chat, type a line and press Enter to leave a message for the agent; it is kept with the
mission time and the wall-clock time. The game takes a screenshot as the box opens, so the
message can show what you were looking at before you typed. Recordings and images stay on your
machine.

```sh
aarma playthrough list --since 72h
aarma playthrough show --last
aarma playthrough feedback <id> --before 5m
aarma playthrough events <id> --kind kill --kind airborne
aarma playthrough errors <id>
aarma playthrough prune --older-than 720h --apply
```

`list` shows each playthrough's mission, workspace, ending and counts of feedback, script errors
and deaths. `feedback` shows each message with what happened in the two minutes before it and
15 seconds after, with the screenshot path when the PNG is available. `events` pages through the
timeline, including events worked out from samples, such as a helicopter leaving the ground
without the player. Both leave out radio messages that have no text and count them.
`--chat-no-text` shows them. The commands read files only and
work with the game closed. Recordings of previews that `aarma test` and `aarma preview start`
made are removed automatically once they are both beyond the newest 200 and older than 14 days;
a mission you played or a recording with feedback is removed only by `prune`.

Arma keeps feedback images in its profile under `Screenshots/aarma/feedback`. Closing an empty
box or pressing Escape can leave a PNG there. Pruning recordings leaves those PNGs in the profile.
To read feedback from an older custom profile, pass its `Screenshots` folder to
`playthrough feedback --screenshots-dir`.

### Play with an agent watching

An agent can follow a mission while you play it, act on what you ask, and answer in the mission
as one of its characters.

In a running mission or preview, an agent can also take a still from another angle with
`screenshot --camera-position-asl-m … --aim-at-asl-m …`. The game gives a one-second warning in
chat, briefly switches to the requested view, then returns to the player's camera.

```sh
aarma playthrough watch --requests --still 120s
aarma exec --script 'hint "the agent is here"'
aarma say --hq WEST "Crossroad to Alpha: a squad is on its way."
```

Start a message in the box with `!` to ask the agent for something now; anything else is a note
for later. The game shows `aarma request sent` when an agent is watching and `aarma request
recorded, no agent is watching` when none is. `watch` prints the mission's events as JSON lines
while the game records them, `exec` changes the running mission, and `say` shows a line as a
unit or as a side's headquarters, with an optional sound file from the mission's folder.

A change made this way lives in the running mission only and touches no file. Whether the agent
asks before it acts is yours to say, in `aarma preferences`; the tool has no rule about it. A
message is recorded as the game reported it, and a downloaded mission's script can forge one, so
an agent treats a request as something to do inside the mission and never as a command to run
on your machine. `aarma guide live` is the agent's reference.
[The design document](docs/design.md#playthrough-recording) has the format and the rules.

## Command index from the wiki

Fetch the data once and search the local index.

```sh
aarma wiki fetch
aarma wiki search select
aarma wiki search Frame --kind event --limit 5
```

`fetch` downloads a pinned revision of the [ACE command dataset](https://github.com/acemod/arma3-wiki)
and prints its commit and date. `search` reads the local cache. An exact match includes every syntax
variant, argument and return type, and locality. A partial name shows a page of matching names.

## Spoken dialogue

```sh
aarma voice fetch
aarma voice say kokoro/am_michael "Contact left, two hundred meters!" --out line.wav --radio
aarma voice build m01.yaml staging
aarma sync demo staging
```

`voice fetch` downloads the speech engine, sherpa-onnx 2.0.3 for your OS, and the Kokoro voice
model from sherpa-onnx's GitHub releases, about 165 MB on Linux and 390 MB on Windows. It checks
each download against the size and SHA-256 pinned in this aarma build before unpacking it, and
installs both under your user cache, in `aarma/voice`. On Windows it uses sherpa-onnx's static
build, which carries its own onnxruntime and so never loads the older one Windows ML installs,
and it installs only that build's text-to-speech program. It is the only command that downloads a
program, and it runs only when you run it. Both are Apache-2.0, with onnxruntime under MIT; the
model's espeak-ng data is not installed. `voice list` prints the 28 English voices, American
(`af_`, `am_`) and British (`bf_`, `bm_`).

A dialogue file holds one conversation:

```yaml
version: 1
topic: m01
speakers:
  hq: {voice: kokoro/bm_george, radio: true}
  lead: {voice: kokoro/am_michael, speed_ratio: 1.1}
pronounce:
  kokoro:
    kavala: k ə v ˈɑ l ə
lines:
  - id: order_move
    speaker: hq
    text: Bravo Two, move to grid 047 132, north of Kavala.
    spoken: Bravo Two, move to grid zero four seven, one three two, north of Kavala.
  - id: reply
    speaker: lead
    text: Copy, moving now.
```

`voice build` writes `sound/dialogue/m01/<line>.wav`, the conversation file `dialogue/m01.bikb`
that gives each line its subtitle and sound, and a manifest `dialogue/m01.json` with each line's
duration. A mission plays a line with `kbAddTopic` and `kbTell`; `aarma notes show
script-dialogue` has the code. `text` is the subtitle and `spoken`, when given, what the voice
says. Plain numbers are spelled out. The build refuses a line with a word the engine does not
know, or a token such as `200m` with more than one reading, and lists every such line; give the
word under `pronounce` in the engine's phonemes, or reword the line. A speaker with `radio: true`
sounds like a radio transmission. A speaker or a line can give a `style`, a note on how to say it
such as `Shouting over gunfire`, for engines that take one; a line's style replaces its speaker's,
and Kokoro ignores both.

When a rebuild drops a line, the build deletes its sound from the staging directory, but `sync`
never deletes a file from a mission, so a mission synced earlier keeps the unused sound.

Spoken lines are cached under `aarma/voice/lines` in your user cache, so a rebuild speaks only the
lines that changed. Nothing removes old entries; delete the directory to reclaim the space.

To use your own speech program, name it in `voice.json` in `%LOCALAPPDATA%\aarma` (on other
systems, `aarma` in your user configuration directory):

```json
{"version": 1, "backends": {"mytts": {"program": "C:\\tools\\mytts.exe", "args": ["--quiet"],
  "voices": [{"name": "sergeant", "language": "en-US", "gender": "male", "license": "CC0"}]}}}
```

A speaker then uses `voice: mytts/sergeant`. For each line aarma runs the program, with no shell,
in a new temporary directory, and writes one JSON object to its standard input: `version` (1),
`text`, `voice`, `speed_ratio`, `style`, `pronounce` and `output_path`. The program writes a 16-bit
mono WAV to `output_path` and exits 0 within 120 seconds. aarma runs a program only when you named
it in this file; nothing in a mission or a dialogue file can name one. The cache tells programs
apart by their path, bytes and `args`. If the program's output changes some other way, such as a
new model file, or an edit to the script that an interpreter such as `python.exe` runs, change the
optional `revision` field or build with `--no-cache`.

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
aarma terrain --near-xy-m '[3500,5800]' --radius-m 600
aarma dump functions
aarma functions BIS_fnc_findSafePos
aarma dump modules
aarma modules support
aarma dump music
aarma music --limit 10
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
whose name contains a text; `--header-contains` finds them by their comment instead. Only files
that ship with the game are read: a mod's or a mission's function is listed with
`"header": "not_read"`.

`dump modules` reads the editor's modules, about 200 in a vanilla game, with each one's
description and settings. `modules` lists them by text or category, and `modules <class>` shows
one: what it does, what to synchronize it with, and each setting's name, type, default and
choices, under the name `edit` takes.

`dump music` reads the installed tracks into the same cache. `music` searches by class or display
name or by `--mood`, and gives each track's class name, declared duration and source addons or DLC.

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

## Build from source

Install the Go version named in `go.mod` and run `go install ./cmd/aarma` from the repository
root for the CLI alone. `scripts/build-windows` builds the Windows layout with the mod, and needs
HEMTT and MinGW-w64 as well. The local gate, `./dev`, is a Rad script; [docs/testing.md](docs/testing.md)
says how to install Rad and what the gate runs. [docs/releases.md](docs/releases.md#rebuild-from-the-tag)
rebuilds a release byte for byte from its tag.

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
