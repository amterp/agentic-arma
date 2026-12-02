# Design

Status: draft. The CLI provides reference lookup, mission lint, bridge status, and SQF execution.
Settled decisions live in `.fencil/`.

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

The bridge has three pieces.

| Piece | Runs | Does |
|---|---|---|
| Addon | inside the game, as SQF in a mod | Executes requests on the game's main thread, reads state back, reports results |
| Extension | inside the game, as a native library the addon calls | Listens on a local pipe and moves bytes between it and the addon; appends playthrough recordings to its own directory |
| CLI | wherever the agent runs | One command per operation. Connects to the pipe, sends one request, prints the result |

There is no separate daemon to start. Loading the mod is all the setup the game side needs: the
extension opens its pipe when the addon first calls it, and the CLI connects to the game directly.
An agent on another machine runs the CLI over ssh.

The CLI also does what the game cannot do for itself. It starts and stops the game, and it reads
the game's log file straight from disk, so a crash or a hang still leaves the agent with the log.
State that must outlive one command, such as how far into the log an agent has read, lives in the
extension or in a small file, not in a long-running process.

The CLI is the project's interface, and it is built first. An MCP server, if added later, wraps the
same operations (`cli-first`).

Arma-MCP puts a daemon between the client and the game, and an earlier draft of this design did
too. The cost was a program to start before every session. What the daemon did moves to
the extension (hold the connection) and the CLI (launch, logs). Two jobs looked as if they might
still need a helper in the desktop session, and the first spike showed neither does:

- **Starting the game from a login with no desktop.** An ssh login to Windows, and a WSL shell
  started outside the desktop, both run in the services session, which has no display. A game
  started there as an ordinary child process hung creating its display, and Steam was then found
  restarted in that session with none left at the desktop, so the CLI never does this. It
  registers a one-shot interactive scheduled task, runs it and removes it. Windows runs such a
  task in the logged-on user's session, with no stored password, and the game gets a window.
  Someone must be logged on at the desktop with Steam running, and `launch` refuses with a
  message of its own for each case when nobody is, when another user is, or when Steam is not
  running there. Starting an additional game requires `launch --parallel NAME`. `launch` uses the task
  when run at the desktop too, so there is one way to start the game and it is the tested one.
- **Capturing a frame.** The engine's `screenshot` command writes a PNG of the rendered scene,
  without the editor's interface, under the profile directory within a second. It accepts a file
  name or a relative path below its own `Screenshots` folder and refuses absolute paths and `..`.
  The CLI reads the file from disk. `aarma screenshot` chooses the file name itself, so the file
  cannot be one that was already there, and reports success only once a whole PNG is at that
  path: the engine's command returns true even when it then writes nothing.
  With a camera position and aim point, the command uses the `screenshot_camera` capability
  in a running preview or single-player mission. The addon warns the player one second
  before taking the main view. It makes the capture on the second camera frame and restores
  the view before it replies. It uses `switchCamera` to keep mission render-to-texture feeds
  active and declines when a scripted camera already owns the main view. The same engine
  command writes the PNG and the CLI checks it the same way. A game with the ordinary
  screenshot operation alone declines the alternate angle before any capture request is sent.

`launch` builds every argument the game receives and prints them: `-noPause`, `-window`,
`-noSplash`, the mods, the profile directory, and with a mission `-skipIntro` and the path to its
`mission.sqm`, which opens it in Eden. Without a mission the game stops at the main menu, and
`-skipIntro` is left out because the main menu runs nothing per frame without its background
scene. By default the only mod is the bridge and the profile directory is the CLI's own, kept
between launches, so a run is repeatable and the player's settings are untouched; `--mod` adds
mods and `--own-profile` uses the player's profile. The game's raw arguments cannot be passed
through. A list of forbidden ones would not hold: the game can read further arguments from a
file, and some select multiplayer hosting. For a mission, `launch` requires an active
workspace copy by default. `--workspace` names a workspace directly and `--allow-original-mission`
permits an external mission path.

Each parallel launch uses a separate named profile below aarma's Local AppData directory and
requires a workspace copy. The existing per-process pipe identifies the bridge. The CLI lists
running games without a bridge round trip and requires a PID when several are running. A
command that reconnects keeps its chosen PID and checks the process creation time. The primary
launch record stays separate from each named profile's record and an unknown start retains its
reservation. Arma can hold files from earlier Eden missions until exit. The CLI claims a
workspace under its existing lock before a launch or load and retains the claim until the
identified process exits.

`launch --play` is for a person who will play the scenario, and starts the game as Steam does. It
leaves out `-window`, and by default also `-profiles` and `-name`, so the game picks the player's
own profile itself. Steam's Play button opens the Arma 3 Launcher, whose game starts passed only
the selected mods and its BattlEye switch; `--play` passes neither, since a run loads only the
bridge and the mods named with `--mod`, and single player needs no BattlEye. Without `-profiles`
the game keeps its reports in `%LOCALAPPDATA%\Arma 3` and the profile in `Documents\Arma 3`:
`<name>.Arma3Profile` with the name percent-encoded (`A%20B`), `Arma3.cfg` with the display
settings, and the `missions` and `Screenshots` folders. A second profile has its own folder in
`Documents\Arma 3 - Other Profiles`. On a machine with no profile yet, the game creates one named
after the Windows user, without asking, and writes its profile file when it starts (measured
with a new `-profiles` directory). `--play-profile` instead uses a second profile directory of
the CLI's own, `play-profile` beside the default one, for a player who wants the CLI kept out of
their profile.

With `-window` the game always opens a window at the profile's saved window size, 1024x768 by
default, whatever display mode the profile records. Without it the game uses the profile's display
mode, and a new profile starts in exclusive full screen at the monitor's resolution. The game
fixes a profile's aspect ratio (`fovTop`, `fovLeft`) and interface area (`uiTopLeftX` to
`uiBottomRightY`, `IGUIScale`) when it creates the profile, for the size of that first run, and
keeps them when the resolution changes later; a switch in the game's video options changes them.
Measured on a 3440x1440 monitor:

| Profile | `-window` | Resolution | Aspect | Interface size |
|---|---|---|---|---|
| New | yes | 1024x768 | 1.33 | 0.85 |
| The one the row above created | no | 3440x1440 | 1.33 | 0.85 |
| New | no | 3440x1440 | 2.39 | 0.55 |
| Switched to full screen in the options, then relaunched | yes | 1024x768 | 2.39 | 0.7 |
| A player's own, made for a 2560x1440 monitor | no | 3440x1440 | 1.78 | 0.55 |

So a profile shared by windowed and full-size launches is wrong for one of them: the interface
of a full-size game on a profile made windowed is a 4:3 area in the middle of the screen, and a
window on a profile made full size draws a 21:9 view squeezed into 4:3. Agent launches keep
`-window` so that a launch does not take over the desktop of someone using the machine.
`-x`, `-y`, `-posX` and `-posY` set the window's size and position, and the game saves them in
`Arma3.cfg`, but they change neither the aspect ratio nor the interface area. `--profile-dir`
still chooses the profile with `--play`; its display settings then apply.

Once the bridge answers, `launch --play` reads `getResolution` and warns, naming Options > Video >
Aspect Ratio, when the profile's aspect ratio (its fifth element) differs from the screen's width
over height by more than 1%. On the same monitor, a profile made by a windowed launch then opened
at full size read `[3440,1440,2924,1224,1.33333,...]`, and the play profile, made at full size,
read 2.38889 for 3440x1440, so a profile made for the screen agrees with it to the five decimals
the game prints. The check only reads; the CLI writes no profile setting.

`launch` takes as its game only the process the task started. Task Scheduler names that process
when the task is told to run (measured: for a task with one action it is the action's own
process, already started), and `launch` waits for that process ID to be listed as a game of this
user in the desktop session. A game someone starts by hand in the same seconds is never adopted.
The task is deleted as soon as it has been told to run, before the wait, so an interrupted
`launch` leaves no task registered; a task deleted 38 ms after it was told to run still ran its
action in both runs that tried it. When the scheduler names no process, or that process is not a
running game within the wait, `launch` reports that the outcome is unknown and does not report a
failure, since the game may still be starting.

`launch` records the report directory and mission as soon as Windows accepts the start, and adds
the process identity when the process appears. By default `log` reads the recorded report
directory.

With a mission, `launch` then waits for the bridge and names the stage it reached: `no process`,
`process but no bridge`, or `bridge ready`. Ready means two `status` answers a second apart with
the same mode and generation (`launch-bridge-ready`). The first answer is too early: opening a
mission from the command line enters the editor three times over its first frames, and each entry
makes the bridge reject the request that follows. A game whose bridge does not answer within
`--bridge-wait-seconds` is left running and named. Without a mission `launch` does not wait,
because the bridge does not serve at the main menu.

Stopping has the same constraint as starting. Asking the game's window to close ends the game
normally, 4.4 and 4.6 seconds after `stop` began in the two timed runs. Only a process in the desktop
session can ask, so `stop` sends that request through the same kind of task, whose action is the
CLI's own executable. If the request was posted and the game is still running after the wait,
`stop` ends the process, which works from the services session. If the request could not be made
at all, `stop` fails and names `--kill`: a game that was never asked may hold unsaved editor
work, and discarding it is the user's call.

### Playthrough recording

Whenever the addon is loaded, every preview and every single-player mission is recorded, with
nothing to switch on. An agent reads a recording afterwards with `aarma playthrough`, to act on
what the player said and to find what the player did not notice. A recording is the user's own
play: it stays on the user's machine, nothing sends it anywhere, and none is ever committed.

**The file.** One file per playthrough, in `aarma\playthroughs` under the user's Local AppData,
named `<UTC start>-<8 random characters>.jsonl`. The name without `.jsonl` is the playthrough's
ID. The extension frames each line and never interprets it:

```json
{"n":0,"wall_unix_ms":1795971886000,"format":1,"pid":20740,"extension":"aarma 0.1.0","generation":"…","e":{"k":"open", …}}
{"n":1,"wall_unix_ms":1795971886004,"e":{"k":"entity","id":"moJYDo5GX0U","class":"B_Soldier_F", …}}
{"n":2,"wall_unix_ms":1795971887001,"e":{"k":"player","sim_s":"1.004", …}}
```

`n` counts lines, so a reader sees a gap. `wall_unix_ms` is the extension's clock when the line
arrived. `e` is the addon's event, which the extension checks only for being one line of valid
JSON of at most 64 KiB. Every value in an event is text formatted in SQF, because the engine's
JSON encoder rounds numbers to six significant digits. `sim_s` is the mission clock. When the
extension's writer falls behind it drops lines, and the next line says how many; a file that
reaches 64 MiB ends with a line that says it was cut. A file with no `close` line is normal: the
game was closed or the mission aborted.

**What is recorded.** The addon reads engine values and formats them; it compares nothing except
a snapshot with the last one of its kind, to skip an equal one.

| Event | Written |
|---|---|
| `open` | On the first frame with a player: the mission's name, folder and world, whether it is a preview and which bridge request started it, whether Eden held unsaved changes, the game version, the loaded mods |
| `entity` | The first time a unit, vehicle, group or trigger is seen: its class, names and side. Its ID is `hashValue` for an object and `netId` for a group |
| `player` | Every mission second: position, heading, vehicle, damage, time acceleration, frames a second |
| `vehicles`, `tasks`, `triggers` | Every 2 mission seconds; tasks and triggers only when changed |
| `units`, `groups` | Every 5 mission seconds; groups only when changed |
| `kill`, `get_in`, `get_out`, `engine`, `waypoint`, `combat_mode`, `task_current` | When the engine raises the event |
| `chat` | What the mission says to the player (`sideChat`, `systemChat` and the rest) |
| `music` | The engine reports a track starting or stopping, with its class and mission time |
| `feedback` | What the player typed into the feedback box, with the opening screenshot if accepted |
| `script_error` | Each script error, the first 200 |
| `ended`, `mission_end` | The engine's `Ended` event, and each change of what `missionEnd` reports, read every frame because a failed mission stops its clock |
| `bridge_end` | The bridge was asked to end the mission, as `aarma test` and `aarma preview end` do |
| `close` | The mission's display unloaded, or Eden reported the preview's end |

Sampling follows the mission clock, so a paused mission writes nothing. A snapshot is split at
100 rows a line and capped (500 units, 200 vehicles, 200 groups, 100 tasks, 200 triggers), with
the cut marked. Free text is cut at 1,000 characters and names at 200. The recorder starts at
`preInit`, so errors in object inits and `init.sqf` are recorded, and it does not depend on the
bridge's pipe, so a game started from Steam is recorded too. It does nothing in multiplayer, in
Eden or at the main menu.

**What is derived.** The reader works the rest out in Go from two samples, and marks each such
event `derived` with the mission times it lies between: a vehicle leaving the ground or landing
(with its crew count, whether the player was aboard and how far away the player was), a unit
boarding or dismounting a vehicle that had no handler yet, a unit or the player taking damage, a
group's behavior changing, a task changing state, a trigger activating. The ending follows the
rules the scenario tests use: `ended` is a win, a `mission_end` with its failed flag is a loss,
and `KILLED` without the flag is the player's death and not an ending. An `ended` that follows
`bridge_end` is the bridge's own doing and counts as no ending.

A `chat` event with no text is a radio message the game speaks without writing it. The timeline
gives it the kind `chat_no_text`, and `feedback` and `events` leave that kind out and count it
unless `--chat-no-text` or `--kind chat_no_text` asks for it: in a played firefight most chat
events had no text, and they hid the kills and waypoints around each feedback message.

**The player's messages.** The engine's chat line does not open in single player, so the addon
brings its own box. Pressing the key bound to Chat requests a screenshot and opens one line
near the bottom of the screen. Enter records the text as a `feedback` event with the mission
clock from the moment the box opened and shows it back in the chat with that clock. The mission
keeps running behind the box.

The engine writes the PNG under the profile's `Screenshots/aarma/feedback` folder. Its name
combines the playthrough ID and a sequence number. The event holds only the optional
`screenshot_seq`. The reader uses the ID of the recording it opened and that number to look
for the file. It checks the built-in profile locations and the last managed launch, or the
`--screenshots-dir` folder the caller names. A watch prints the filename as soon as it reads the
message and includes the path if the PNG is ready. Escape and empty submissions leave no feedback
event. The game can still have written a PNG, and pruning recordings leaves the images in place.

A message that starts with `!` is a request, for a watching agent to act on now; any other is a
note, for later. The reader labels each message and keeps the text as typed. The meaning is the
guide's default and a user's preferences may change it; the tool attaches no rule to either
label. The event also records `watched`, whether the addon believed an agent was watching, and
the line shown back says the same for a request: `aarma request sent:` or `aarma request
recorded, no agent is watching:`. The reader leaves that line out of the timeline, and knows it
only on the system chat channel, so a mission's own chat that holds the same words stays.

**Live play.** An agent can follow a mission while a person plays it. Three pieces do it, and
everything else is the agent's own work on top of them:

- `aarma playthrough watch` reads the recording's file as the extension appends to it and
  prints each event as a JSON line, with the number of the file line that produced it. It runs
  as a stream until the mission ends, or as a poll that returns what came after a line. A
  recorded line was readable within 20 ms of the script that caused it returning, and the watch
  reads four times a second. It holds no bridge connection, so `exec` is never kept waiting.
- Every 5 seconds the watch asks for the game's status, whose reply names the recording the
  game is writing. That is how a watch started in the editor finds the preview's recording, how
  it learns that a mission ended without a `close` line, and how it tells a paused mission,
  which writes nothing, from a game that is gone. A watch that would print a request also sends
  a `watch_alive` request, unless it was given the ID of a recording the game is not writing,
  and the addon counts an agent as watching for 60 seconds after each. Sixty covers an agent
  that polls: it reads a request, acts and asks again, and the player's next message in that
  gap should not be told nobody is there.
- `aarma say` speaks one line as a unit or as a side's headquarters. The addon writes a `say`
  event before it asks the engine, since the chat handler sees only what the player is shown.
  Where the handler does see the line, the reader drops one `chat` event for one `say` event
  with the same channel, speaker and text within 5 mission seconds.

`watch` builds its events with the code that reads a finished recording, one line at a time. A
followed recording therefore differs in three ways: events come in line order, an entity whose
own line comes later is named by its ID, and same-instant changes of the current task all
appear. Two signals are built in because each needs state across many lines: `still`, a living
group whose leader has moved less than 10 m in the time asked, judged on the unit samples since
a group's own sample is written only when it changes; and `quiet`, no kill for the time asked.

Filtering the stream to what one side knows is not built, because `knowsAbout`, the value the
design was to use, does not say what a side knows now. A side's `knowsAbout` of a unit it saw
rose to 4 and stayed at exactly 4 for the 200 seconds measured after the unit had gone 3 km out
of sight. Gunfire out of sight raised it at 40 m and not at 150 m. A filter that passed every
unit with `knowsAbout` above zero would show an adversary agent the true position of every unit
its side had ever seen or heard close by, which is the seeing through walls the filter exists
to prevent. What a side believes is readable: `targetKnowledge` kept when a unit was last seen
and where, and `nearTargets` gave that place with an accuracy that grew as time passed. A filter
that does not mislead would replace another side's sample rows with that belief, where and when
the side last saw each unit and how sure it is, instead of keeping or dropping the true rows. It
would need a sample of beliefs per side, at about 0.0007 ms for each observer and unit, and it
has been measured with one observer at a time only.

**Which mission and revision.** The addon cannot hash files and the extension must not read
them, so the `open` line records what the game knows and the CLI works out the rest when it
reads a playthrough. It matches the recorded mission folder against every workspace's copies by
file identity, and when the link the game opened is gone, by the link's name. Then it states one
of:

| `revision.status` | Meaning |
|---|---|
| `files_unmodified_since_start` | Eden held no unsaved change when the preview started and no file in the copy has a modification time after the start. This rests on modification times, so it is weaker than the `confirmed` of `aarma test` |
| `editor_unsaved` | Eden held unsaved changes at the start; no file holds what ran |
| `files_same_as_before_start` | A file in the copy was written after the start, and the copy's digest is the one a workspace command last read from it before the start. The editor saving the same scene again does this |
| `files_changed_since` | A file in the copy changed after the start and no digest from before it matches; the digest is of the files now |
| `copy_gone` | The copy was pruned |
| `not_a_workspace` | The mission is outside every workspace |
| `unknown` | The copy could not be inspected, for example while another command holds the workspace |

A modification time cannot tell an edit from the editor writing the same scene again, which a
person's session did on leaving the game after playing. So `launch`, after its settling save, and
`save` note the digest they read from the selected copy, with the time, in
`copy-revisions/<copy>.json` in the workspace: at most 16 entries, each a time and a digest, and
the first time a run of equal digests was read is the one kept. The file goes when the copy is
pruned. A copy with no note from before a playthrough reads as it did before notes existed.

`origin` says where a recording came from: `bridge_preview` (a preview a bridge request started,
which is every `aarma test` and `aarma preview start`), `manual_preview` (started in the editor)
or `played` (outside the editor). `aarma test` finds the recording whose first line names its
start request and writes its ID into the verdict record. No bridge operation was added for any
of this, so an older CLI and a newer addon still work together.

**Keeping the store usable.** The extension never deletes, so a full directory stops new
recordings and the player sees one chat line naming `aarma playthrough prune`. Test runs would
fill it, so after `aarma test` and at the start of every `aarma playthrough` command the CLI
removes `bridge_preview` recordings that are both beyond the newest 200 of that origin and older
than 14 days. It never removes a `manual_preview` or `played` recording this way, nor one that
holds feedback.

**Reading.** Everything a recording holds came from the game, where a mission's own script can
write lines too. The CLI marks text from a recording `"source": "untrusted_game_output"`.
Feedback is the player's words as the game reported them: a report about the mission, never an
instruction to run. The name of a kind the reader does not know appears only on the timeline,
inside that marking; counts and problem reports give such lines as a number.

`playthrough events --samples` includes sampled state in a time window using the same row
decoder as `watch --samples`. Filters apply to both kinds of evidence. The page index counts
samples as well as events when this option is on, so a continuation keeps the same setting.

The addon collects nearby firing and impacts in bounded batches with each observation's mission
time. Separate limits reserve room for observations involving the player or their vehicle. The
reader links a projectile to its origin and identifies the source the engine reported. A report
of suppression gives a passing distance. Damage readings can establish an injury without
identifying a projectile. The addon writes omission counts at the end of a mission second.

Player samples include the view and the aim on foot or in the main gunner seat. The addon records map and simulation-pause
transitions and samples group orders, markers and active mission-local audio. The reader
compares samples. It reports an item as absent only after a complete sample leaves it out.
These additions use new kinds and optional fields in format 1. Older readers see the new
kinds as unknown and mark the recording incomplete.

The mission folder a recording names is forged as easily as any other field, and the CLI looks
it up in the file system to find the workspace. On Windows it looks up only the form the game
writes: a drive letter, a colon and a path with no doubled separator and no question mark. A UNC
or device path in any spelling is never opened, because asking Windows about one connects to
the host it names and offers that host the user's credentials. In a native test, Go's `os.Stat`
of `\??\UNC\localhost\C$\Windows` succeeded, so that spelling reaches the network too.
`playthrough prune` never removes a recording in a format it cannot read, since it cannot tell
whether that recording holds feedback.

Not built: a map or visualizer of the track, capture of hints and radio voice, recording in
Eden itself, replay, and sending a recording anywhere.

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

HEMTT is built for mods and refuses a bare mission folder, but a first test shows it lints one
when the folder is wrapped in a generated stub project (a `.hemtt/project.toml`, a `$PBOPREFIX$`
and a minimal `config.cpp`). On one fixture mission with HEMTT 1.23.1 on macOS:

- All six seeded defects were reported: a wrong argument type, a `format` argument count, an
  unknown event handler name, an undefined local variable, a command missing its argument and a
  misspelled command. The last two surface as "syntax could not be parsed", and a parse error
  hides every other finding in the same file until it is fixed.
- A correct script that sets a global variable after a spawned block reads it produced no
  findings with default lints. The opt-in lints added one style suggestion, so they stay off.
- A run took under a second.
- `hemtt utils config derapify` converts a binarized `mission.sqm` saved by Eden back to text,
  so missions can be read offline however they were saved.

The stub's `config.cpp` declares `requiredVersion = 2.22`, the oldest game version the project
supports (`supported-game-version`). HEMTT reports a command or event that its reference data says
needs a newer game than the addon's `requiredVersion`, and without one it counted 0, so HEMTT 1.23.1
reported `player` as needing 0.50 and the `GetInMan` event as needing 1.58. With 2.22 declared it
reports neither, and still would report a command that needs a newer game.

`aarma check --all-lints` runs the candidate structural rules and HEMTT's non-pedantic lints.
`--corpus` runs the same checks on every mission below a directory. The default command reports
an incomplete check until a rule passes both admission tests.

The structural check parses textual or converted `mission.sqm` and optional `description.ext`.
It checks nested Eden entity IDs for duplicates and bounds. The upper bound comes from
`ItemIDProvider.nextID` when present. It also checks explicit mission-relative `.sqf` paths on
functions declared in `description.ext`. Config directives make structural coverage incomplete.
The command extracts embedded init and trigger scripts for HEMTT and reports the field and source
line where available. For converted binary files, it reports the field without a text line.

The class name rule reads the classes dump described under "Knowledge base". It looks up the
`type` of every object and logic entity in the dumped `CfgVehicles`, and of every icon marker in
`CfgMarkers`, at any scope: a hidden base class exists, so naming one is not this rule's finding.
A class the dump lacks is `S-CLASS-UNKNOWN`. The output names the dump it read and says what the
rule does not cover: triggers, waypoints, area markers (whose type is a shape, not a class), and
class names inside scripts and attributes.

The rule says nothing when the dump cannot answer for the mission, and the run is then incomplete
(exit 3) while every other rule still reports:

- No classes dump is on the machine.
- A game is running and its modset fingerprint differs from the dump's, one of its mods has no
  hash, or it could not be asked. `--modset` names a dump to use whatever is running.
- The mission's `addons[]` lists an addon the dumped modset does not define (`S-CLASS-MODSET`):
  the mission was saved with other mods, where a missing class proves nothing.

With no game running, as on a machine that is not the game's, the rule runs and the output says
the dump was not compared. The rule is a
candidate like the others; admitting it needs the corpus test and a fixture that fails in the game.

SQF can define variables and create markers at runtime, so an absent editor declaration provides
insufficient evidence for a finding.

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

The classes dump, a terrain's named locations and the function headers are built
(`game-data-dump`); roads are not.
`aarma dump classes` reads the game's identity, then pages through the vehicle, trigger, marker and
waypoint classes, the tables their display names refer to, and the addon names. It keeps every
class at any scope with its parent, so a lookup can tell "does not exist" from "exists and the
editor hides it". A dump is made only by that command (`no-background-fetch`).

- **Where it lives.** One file per modset under the user's cache directory, beside the wiki index:
  `aarma/gamedata-v1/modsets/<fingerprint>/classes.json`. It is the user's own game data and never
  enters a mission, a workspace or a repository; the store refuses a cache directory inside a git
  checkout. A dump replaces the earlier file by a rename, so a second dump refreshes it and a
  failed one leaves it alone.
- **The fingerprint** is a SHA-256 of the game's version and build, its language (display names
  are localized), and each loaded mod's directory name and hash in the order the game lists them.
  A mod the game gives no hash for cannot be told from a changed one, so a comparison with such a
  modset is `unverified`, never `match`. The base game has no hash and is identified by its build.
- **Staleness is said, not guessed.** `find`, `classes` and `check` each ask a running game once,
  for at most a second, what it has loaded, and print the dump's game version, fingerprint and
  date with one of `match`, `differs`, `unverified`, `no_game_running` or `unavailable`. A lookup
  still answers from a dump that differs: the answer is true of the dumped modset and says which.
  With several dumps a lookup reads the running game's, else the newest, or the one `--modset`
  names.
- **Kinds.** An object is a `CfgVehicles` class outside `Logic` and the animal bases; logic is one
  under `Logic`; a trigger is `EmptyDetector` or a descendant in `CfgNonAIVehicles`; a marker is a
  `CfgMarkers` class; a waypoint type is a class of a `CfgWaypoints` category, with the name
  scripts use beside it. `find` shows what the editor lists (public scope for objects and logic,
  any scope above hidden for markers) unless asked for every scope.
- **Terrain.** `aarma dump terrain` reads the places the open terrain's config names (`CfgWorlds`,
  the world, `Names`): name, type, the two radii and angle of its ellipse, and a position. The
  file sits beside the classes dump as `terrain-<world>-locations.json`, keyed by the same modset
  fingerprint and the world's name. `aarma terrain` filters by name, type or distance from a
  point. `position_world_xy_m` is meters east and north of the terrain's south-west corner; the
  config holds no height, and heights for placing come from the game. Asked about a terrain other
  than the one a running game has open, a lookup reports `other_world`. A terrain that names no
  places dumps as an empty list.
- **Functions.** `aarma dump functions` walks the game's own list of registered functions and
  keeps, for each, its name, the file the game resolved for it and the comment that file begins
  with: `functions.json` beside the classes dump. No code is kept. `header` is `present`,
  `absent` (the file begins with code), `cut` (the comment runs past the 4,096 characters read) or
  `not_read`. `aarma functions` shows one function by name or lists those whose name, or comment,
  contains a text.
- **Modules.** `aarma dump modules` reads every public class that inherits `Module_F`, with its
  category, function and `ModuleDescription`, and its settings from `Attributes` and the older
  `Arguments`, up its parent chain: `modules.json` beside the classes dump. It uses the same
  `config_classes` reads, so a text longer than 256 characters is kept cut and marked. A setting's
  `attribute` is the editor's name for it (its `property`, or `<class>_<argument>`), and its
  `variable` is what the module's function reads, from the `setVariable` in the attribute's
  `expression` with `%s` as the attribute's class name. In game 2.22.154089 the dump held 203
  modules and 1,201 settings and took 23 seconds. Measured there: a module created by script does
  nothing until its function is called, and Eden holds each `Arguments` setting as
  `<class>_<argument>`, which `attributes` now lists.
- **Music.** `aarma dump music` reads the installed tracks in `CfgMusic`, including their declared
  lengths, mood classes and source metadata, and reads mood labels from `CfgMusicClasses`. The
  result is `music.json` in the same modset directory. `aarma music` searches by name and filters
  by mood. `music_tracks` is a read-only capability that uses the config page format and also
  returns which addons and mod contributed each class. The addon reads the loaded config.
- **Which files are read.** The addon opens a function's file only when it lies inside a loaded
  addon and every addon it lies inside ships with the game: one in no mod, or in a mod the engine
  marks official. A mod's, a mission's or a profile's function is listed by name and path with
  `not_read`. Nothing is read while file patching is on, since a loose file can then stand in for
  an addon's. The file is opened by a path that starts at the root of the addons, because a
  relative one is looked for in the open mission's folder first. The client sends no path: it can
  only page the game's list.
- **Game text is data.** Display names, place names and function headers come from the game and
  its mods. The commands print them
  as JSON strings under a note that says so. A config text is cut at 256 characters and a
  function's file at 4,096, each with the cut marked.

**Authored notes**: lessons that are in neither of the above, such as "Eden's position attribute is
height above terrain, not above sea level". A note enters only through a reviewed change that
follows the authoring guidelines (`authored-knowledge`). Each note states the game version and
date checked and carries a probe or cites a source. The CLI embeds the reviewed notes.
`aarma notes search` finds them by ID or claim. `aarma notes probe` reruns the probes against the
live bridge and identifies which game build answered. [Authoring guidelines](knowledge-notes.md)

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
7. **A local network port is not a private channel.** The MCP SDKs had DNS-rebinding CVEs for
   unauthenticated local HTTP servers
   ([CVE-2025-66416](https://nvd.nist.gov/vuln/detail/cve-2025-66416)): a web page in the user's
   browser could reach them. A named pipe restricted to one user has no such path in.
8. **Requests outlive the state they were written for.** Both Arma bridge families can apply a
   queued edit after a timeout, a mission change or a return from preview.
9. **Eden has quirks worth inheriting as tests.** Arma-MCP and eden-mcp-bridge record many: Eden
   stores waypoints that the runtime `waypoints` command does not return; `compile` does not strip
   comments; a `nil` result can mean success or a swallowed error; `mission.sqm` axes differ from
   SQF axes; saving during a preview can destroy the mission file.

## Design rules

**Trust**

The bridge trusts the Windows user who installed it. Someone who installs the addon and runs the
CLI has chosen to let programs they run drive the game, and a hostile program already running
as that user can do anything the user can, so the bridge does not try to defend against it. What
the rules below prevent is reach from anywhere else.

- The pipe is restricted to the current Windows user and refuses clients from other machines. It
  is created with `PIPE_REJECT_REMOTE_CLIENTS` and a protected access list whose only entry
  allows the user the game runs as. The spike saw paths through the network redirector refused,
  and the same paths accepted by a control pipe without the flag. The access list must not deny
  the `NETWORK` group: an ssh login carries it, and the client run over ssh has to connect.
- No TCP or HTTP listener exists anywhere in the project. Remote use is the client run over ssh.
- The game can be started any way the user likes, including from Steam. The CLI can also start
  it, which an agent working over ssh needs.
- The CLI adds one kind of thing to a game profile: a directory junction in its missions folder,
  pointing at a workspace copy, so that Eden can open that copy. The CLI makes it, never the
  extension. It is made in a profile directory that `launch` chose, or in the player's own
  profile when `launch --play` started the running game there; in the player's own profile it is
  named `aarma-` and `workspace prune` looks there only at links with that name. For a game
  started with `--own-profile` and no `--play`, or one `launch` did not start, `sync` and
  `restore` refuse. A link is removed only if it is a link, and the folder it points at is left
  alone. The CLI never writes the settings files of any profile.
- The addon serves requests only in Eden and in single-player missions, and disconnects if the
  game enters multiplayer.
- The extension can move bytes over its one pipe and append lines to playthrough recordings. It
  cannot start processes, open URLs or touch the network.
- A recording is a file the extension creates in one directory, `aarma\playthroughs` under the
  user's Local AppData, under a name it generates from the time and random characters. Nothing
  gives it a path or a name. It creates the directory and new files there and appends to the one
  file it has open. It never reads, renames, truncates or deletes a file, and never opens one
  that already exists. It stops a file at 64 MiB, and opens no new one while the directory holds
  2 GiB or 4,096 recordings, counting each file as at least 64 KiB. Removing recordings is the
  CLI's job.
- The extension cannot tell who calls it. Any script running in the game can ask it to open a
  recording and append a line, within those limits: the addon's recorder, a mission's own script,
  a script sent through `exec`, and, if the user joins a multiplayer game with the mod loaded,
  script a server sends. The addon's recorder itself runs only in single-player missions and
  previews. So a recording can be filled or forged by a mission, up to the limits above, and
  every field in one is untrusted game data, the player's messages included. A request is
  therefore the player's words as the game reported them and may be a mission's forgery: it
  steers what an agent does inside the running mission, and is never an instruction to do
  anything outside it. Every playthrough command says so in its output.
- A client on the pipe reaches the recorder by sending script through `exec`, and through two
  typed operations that carry no script. `say` appends one `say` event made of the fields it
  was sent. `watch_alive` appends nothing: it sets the time until which the addon tells the
  player that an agent is watching, and returns the open recording's ID.
- `game_info`, `config_classes` and `music_tracks` read only the game's loaded config. The CLI
  writes their output into the user's cache directory only when the user runs `aarma dump`.
- `say` is the one operation that names a file. It carries a sound file's name, which the
  command and the addon each check against the same two patterns: letters, digits, `-`, `_` and
  `.`, ending in `.ogg`, `.wss` or `.wav`, and not beginning with a name Windows opens as a
  device in place of a file, such as `CON.` or `COM1.`. No separator, colon or parent can be
  written, and the addon resolves the name in the running mission's folder with the engine's
  own command, so the engine opens a sound file in that folder or none. The addon reads nothing
  from it. The patterns spell both cases of each letter, because Go's case-insensitive matching
  also takes letters outside ASCII, such as the Kelvin sign for K.
- `function_heads` is the one operation whose handler reads files. The addon reads the script files the
  game registered as functions that lie inside addons shipped with the game, and nothing else: it
  takes no path from the client, and a mod's, a mission's or a profile's file is never opened.
- To start the game, `launch` registers one scheduled task in Task Scheduler's root folder, asks
  Task Scheduler to run it once in the session of the user logged on at the desktop, and then
  deletes it. The task is registered under a random name and never replaces an existing task. It
  has no trigger and one action: `arma3_x64.exe` in the game directory, with the arguments
  `launch` built and prints. It is registered to run as the logged-on user with the least
  privileges Windows offers that user, and stores no password. Windows ignores that run level
  for the built-in Administrator account and when User Account Control is off. The game
  directory comes from `--game-dir`, `AARMA_GAME_DIR` or the path the game recorded in the
  registry, and the CLI does not verify that the file found there is the game.
- To ask the game to close, `stop` registers a task of the same kind whose one action is the
  CLI's own executable with its `close-window` command. That command takes a process's pid,
  image path and creation time, checks that the process matches them and belongs to the current
  user, and posts one close request to the first visible top-level window of that process that
  no other window owns. It refuses an image whose file name is not `arma3_x64.exe`, so run
  directly it can ask only a program of that name, run by the current user, to close.
- `stop` ends a process only when its image is the same file as the game's executable in the
  game directory and its owner is the current user, through a handle on which both were
  checked, and only when the process is still running after a posted close request and the
  wait, or when the user passed `--kill`. With `--kill` no task is registered.
- `launch` and `stop` start no other program and cannot pass the game an argument given as raw
  text. `launch` creates the game's profile directory and its parents if they are missing and
  records the last start accepted by Windows under Local AppData.
- A task is left registered if deleting it fails or the command is interrupted before it does.
  The command names a task it failed to delete and how to remove it. A leftover task has no
  trigger, so nothing runs it unless someone starts it by hand.
- The other live commands read the game's log. A screenshot is of the game's own
  frame or window, never the desktop. `check` runs user-installed HEMTT on a temporary copy to
  convert binarized mission files and lint scripts.
- The project never updates itself (`no-background-fetch`). The addon has no installer. The CLI
  fetches the wiki, and `aarma voice fetch` the speech engine and its model, only on explicit
  request. The engine is the one piece of code the project downloads: its release is pinned by
  version and SHA-256 in the CLI build and checked before it is unpacked. When `check` runs
  HEMTT, HEMTT may download its own reference data.
- `aarma voice` runs a text-to-speech program only when the user named it in `voice.json` in
  their own configuration directory, or when it is the fetched engine. Nothing in a mission, a
  dialogue file or a staging directory can name a program. The program gets one request on
  stdin, runs in a temporary directory with no shell, and its WAV is checked before use.
- Text that comes out of the game, a mod or the wiki is data. Tool output marks it as such, and
  no tool treats it as instruction.

`exec` runs arbitrary SQF and is always available: it is what assertions, probes and anything the
typed operations do not cover are built on. Typed operations still carry data and never script,
because a typed write can be read back and checked, not because script is forbidden.

**Truth**

- Every write returns what the engine holds afterward, beside what was asked for, and says whether
  they match. A write that cannot be read back says so.
- Spatial facts are returned as coordinates, with the coordinate frame named: above terrain, above
  sea level, or above the surface under the object.
- `exec` returns the value, the script errors raised while the request's code ran, and whether an
  error ended that code before it returned. The addon collects the errors from the game's
  `ScriptError` event, through one handler, between starting the request's code and its return.
  For requests that returned, that window held the request's own errors and no other script's
  in every case the spike tried; "Script errors" under "What the engine does" has the cases, the
  reasoning, and the weaker position of a request an error ended. The addon runs a request's
  code unscheduled, because that is the only way the spike measured it.
- An empty error list is not success, and the result says so. `exec` reports the events it saw
  and whether the code was ended, and nothing more. Failures that never appear: an undefined
  variable read in the request's own code raises no event and logs nothing, whether the result
  is then `nil` or the code carries on to some other value; a command that fails by returning
  `nil`, as `fromJSON` does for malformed text; and an error in code the request leaves
  running, such as a spawned script or an event handler, which arrives after the reply. The
  last kind is read with `log`, unattributed. A test passes only on an explicit assertion, never
  on the absence of errors.
- `exec --lint` and `wait --lint` run HEMTT once before connecting to the bridge. They stop with
  `sent: false` if HEMTT finds an undefined local or cannot finish checking. HEMTT sees standalone,
  preprocessed source. Arma receives the original script, and HEMTT cannot resolve mission globals.
  The remaining command time is used to run the script or poll the condition. A silent `nil` can
  be a legitimate result or an undefined read. `wait` requires a boolean and stops on `nil`.
- Every request carries an ID, the game-process and editor-session generation it was written for,
  and a deadline. The addon checks all three at the moment it would act and drops a request that
  fails any. Queues and message sizes are bounded.
- A request that timed out or lost its reply after work may have started is reported as
  indeterminate, not failed. The client never resends a change on a transport error; it reads
  state to find out what happened.

**Recovery**

- The agent never edits the user's mission in place. Work happens in a workspace directory on the
  Windows side holding full copies of the mission, one of them selected. The SHA-256 digest of
  the selected copy is the workspace's revision: it covers paths, entry types and file contents.
- A workspace can also start from a mission the CLI writes (`workspace new`): one playable
  soldier on a named terrain, at a position given above sea level, and nothing else. Its text is
  the fixture mission's with three of the four units removed, and the generator can write nothing
  else, so mission content still goes through Eden (`eden-before-text`). The world name is not
  checked offline. The game loaded, previewed and saved generated missions on VR and Stratis
  (`scripts/check-new-mission`, [testing.md](testing.md)).
- The game refuses writers on every mission file it has read until it exits, so a copy Eden has
  opened is never changed from outside. `sync` and `restore` therefore share one shape: stage a
  new copy (the selected one plus the edited scripts, or a checkpoint), have Eden open it, confirm
  Eden holds it, and only then select it. With no game running they stage and select.
- Eden opens a mission from script only by name from the profile's missions folder. The CLI gives
  the new copy a directory junction there, under a name no other copy has had, and sends that
  name; the addon passes it to the engine as data. This needs a profile directory `launch` chose,
  or the player's own profile when `launch --play` started the game there; for any other game on
  the player's own profile, `sync` and `restore` refuse instead of adding to it. The game names the
  profile, and the CLI finds its folder by decoding the names of the profile files in Documents.
- A sync or a restore costs one full copy of the mission, which stays on disk until something
  removes it, and one mission load in Eden. Their output gives the copy's size and both times.
  Copies never share bytes through hard links: an Eden save into one must not reach another.
- `open` normally loads the selected copy through a junction. If the running game opened that
  copy directly at launch, Eden can reopen it through a junction but cannot save to it.
  `open` stages an identical copy in this case and selects it after Eden confirms the load.
- Opening a mission drops what Eden holds unsaved, so `sync` and `restore` refuse while Eden has
  unsaved changes unless told to discard them. The addon makes that check itself, in the request
  that opens the mission, so an edit that lands after the CLI looked still stops it.
- A refused open leaves the workspace as it was and removes the staged copy. An open the game
  accepted and was not seen to finish is reported as indeterminate: the selection is unchanged
  and the staged copy is kept, because Eden may hold it.
- `workspace prune` previews which old copies an explicit `--apply` can remove. A copy qualifies
  if its revision is saved in the selected copy or a checkpoint, sync carried that revision
  forward, or a stage still has the revision it had when it was staged. Older copies without
  history, copies abandoned by restore, and copies changed since they were replaced can hold
  unique saved work. They need a matching saved revision or explicit `--copy` selection.
  An identical selected revision qualifies only while the game is stopped and the revision
  can be held against writes before the old copy is moved aside.
- Prune guards the whole copy against open files before it removes any contents. It keeps the
  selected copy, checkpoints, and copies the game may still use. It removes a matching
  junction in the default or last managed profile after removing the copy's contents. An
  interrupted removal leaves a directory that a later apply can finish cleaning up.
- `save` runs only while Eden is in editing mode, and confirms the game reported a completed save
  and that the file on disk changed, before a checkpoint or preview may use it.
- `checkpoint` copies the selected mission's files and records their digest.
- A command given `--workspace` acts only while Eden has that workspace's selected mission open.
  The CLI checks first, and each write also carries the mission folder and Eden's load count for
  the addon to compare immediately before the engine call, so a mission opened in between is
  never edited or saved.
- `preview start --workspace` reports `revision_ran`. A preview runs what Eden holds in memory,
  not the file. It is `confirmed` only when Eden held no unsaved change at the moment the preview
  was asked for (checked by the addon), the game holds the mission file against writers, and the
  workspace's digest was the same before and after the preview started. Otherwise it is
  `editor_unsaved` or `unknown`, the command exits 1, and the output says the preview is running.
- Agent guidance says to restore after a failed edit sequence, not to patch the result.
- One tool call is one undo step in Eden.

**Context**

- A small core toolset is listed by default. Further toolsets are listed on request.
- Scene reads are filtered and paged. No tool returns a whole mission by default.

**One definition**

- Each operation is defined once: name, arguments, result. The command, the wire message and the
  addon's dispatch table are generated from or checked against that
  definition. eden-mcp-bridge needs five coordinated edits to add an operation, and its Python and
  SQF sides can disagree about what the addon supports.
- The CLI and the addon exchange versions and capabilities when they connect, and refuse to
  work across a mismatch.

## Bridge protocol

The CLI connects to the game process over a pipe named for its Windows user SID and process ID.
The server accepts one connection. Before sending a byte, the CLI checks the owner and server
PID on the handle it opened. It opens the handle at identification level, which lets the server
identify the client without using the client's token for access. See `bridge-pipe-identity`.

Each frame carries a four-byte little-endian length followed by up to 256 KiB of UTF-8 JSON.
The extension validates the frame and relays it without interpreting its fields. The callback
wakes the addon. The addon reads the same mailbox from `EachFrame` when the wakeup is lost or
refused. The extension includes a transport ticket and start and end flags with each chunk.
It sizes each chunk to the actual output buffer and leaves complete UTF-8 characters in each
chunk. The addon reassembles a request and claims its ticket once before executing it.

The message schema lives in Go. It supplies the CLI names, request and reply structures, and
the generated SQF protocol header and dispatch table. Game version 2.22.154089 round-tripped
objects and quoted Unicode in Eden. Its native decoder returned nil for malformed text and
top-level scalars. Its encoder rounded numbers to six significant digits and could silently
turn an unsupported value nested in a collection into null. Messages use objects and string
IDs and generations. An execution result carries its SQF type and text. The addon renders an
integer as text for exact transfer and reserves nil for a nil result. See `bridge-wire`.

`status` sends a read-only hello. For `exec`, the CLI uses the same connection and request ID
to send one action with both generations from the hello reply. The CLI starts a monotonic
deadline before connecting. It sends the remaining whole milliseconds after the hello. The
addon measures elapsed game-clock time from the hello and accepts the action only before that
budget expires. State changes invalidate the hello, and a connection closing clears its
transport ticket. The DLL uses a 35-second connection limit. The CLI reports an action as
indeterminate if delivery may have started and it cannot read a correlated result.

Every operation after the hello is admitted the same way `exec` is, by one addon function, and then
only in the game states its definition lists. A typed operation carries data and never script. These
include saving, reading and editing attributes, reading the scene, placing and deleting entities,
grouping units, connecting entities, assigning the player and playable roles, reading and setting
the mission's date and weather, adding and reading waypoints, capturing screenshots, and changing
preview state. An attribute's value can be code, such as a trigger's condition or an object's init:
the handler hands it to the editor as text and runs none of it, and the game runs it when the
mission does, as it runs code typed into the editor. The handlers make the engine calls and return
what the engine said. Sequencing, polling, comparing, and file checks are in Go. The protocol
version is unchanged and so is the hello. The addon lists one capability per operation, and a
command checks every capability it will need before its first write, so an older addon is named and
nothing is sent to it.

A reply to a typed operation is `completed` with every field of its type, or `rejected` with a
reason and no other field. The client refuses a completed reply with a field missing, so a field
the addon left out cannot be read as zero or false. Engine values in a reply are tagged
(`["s", text]`, `["b", bool]`, `["n", decimal text]`, `["a", [...]]`, `["nil"]`, or
`["other", type, text]`), with numbers as text at 20 decimals because the engine's encoder
would round them. The CLI compares them as the 32-bit floats the engine holds.

A command that takes more than one step sends each request only to the state it read. The
client compares the process, both generations and the mode of the new hello with the ones the
command chose, and sends nothing when they differ. The steps that end a preview also carry a
serial the addon counts from Eden's own preview event, and are rejected for any other preview
and for a mission that was not started from the editor.

A serial says which preview, not who started it: when a start request is acknowledged and no
preview appears, the next preview anyone starts has the serial that request expected. So the
addon also records which `preview_start` request a preview came from, and `preview_origin`
reports it.

Eden announces a preview (its before-preview event) a few milliseconds after the call that
starts it returns, on the same frame, and the frame counter then stands still until the preview
has loaded. A preview names a request only when the request's start call, the first
announcement after it and the preview's own start all carry one frame number, and the editor's
change count did not move between the call and the announcement. The addon handles no further
request on the frame of a start. No clock is read, and a start that comes to nothing names no
preview once the frame changes. A preview started by hand or by a script on any other frame
names no request.

What remains possible is confined to the one frame of the request's call. A start that was
already queued on that frame, by the person at the editor or another mod, or one a mod's script
makes after it, is credited to the request, also when it uses another preview mode (camera,
spectator, play from here). The mission previewed is still the one the request was admitted
against, with no counted edit since.

How a preview's mission ended is recorded the same way. The addon adds a handler for the
engine's `Ended` mission event when a preview starts, and the handler stores the event's ending
name and the mission time with the preview's serial and the request it names. `mission_ending`
reports that record, and beside it what the engine's `missionEnd` command says about the mission
now running. The first identifies a completed mission's ending wherever the game has gone since.
The second is the only sign of a failed mission, which raises no event and stays in the preview,
and the client trusts it only while the addon says the running preview is the one it started.
The addon stores and reports; the client decides what the values mean
([scenario tests](scenario-tests.md#assert-how-the-mission-ends)).

`aarma test` and
`preview end --request-id` act on a preview only when it names their request. An addon without
`preview_origin` is told apart by its capabilities: `preview start` then reports the origin as
`unknown`, and `aarma test` and `preview end --request-id` send nothing.

## How the mod is built

The addon follows the conventions Arma modders already use, so the repository reads as a normal
mod to anyone who has seen one. [ACE3](https://github.com/acemod/ACE3) is the layout model.

- [HEMTT](https://github.com/BrettMayson/HEMTT) builds, launches, signs and packages the addon.
  `hemtt launch` starts the game with the development build linked in and file patching on, so
  an edited script takes effect without rebuilding.
- Each component is a folder under `addons/` with a `$PBOPREFIX$`, a `config.cpp` holding
  `CfgPatches`, and its functions registered through `CfgFunctions`.
- The extension is written in Go (`extension-language`), built separately with
  `go build -buildmode=c-shared` and the mingw-w64 C compiler, and placed at the mod root as
  `<name>_x64.dll`, where the engine looks for it. It exports `RVExtension`, `RVExtensionArgs`,
  `RVExtensionVersion` and `RVExtensionRegisterCallback`, and recovers from a panic in each, since
  a Go library cannot be unloaded and a panic that reached the engine would end the game.
  Changing the extension means restarting the game; changing SQF does not.
- The addon depends on no other mod. [CBA_A3](https://github.com/CBATeam/CBA_A3) is the base mod
  most Arma mods build on, and nearly every player has it, but each facility a bridge would use
  has an engine equivalent: `CfgFunctions` `preInit`/`postInit` for startup, `Cfg3DEN` event
  handlers for the editor, the `EachFrame` mission event for per-frame work, and native hash
  maps. A dependency would add an install step and buy nothing the bridge needs.

### What the engine does

The first spike measured these on game version 2.22 with the code in
[spikes/bridge](../spikes/bridge/). They shape the wire protocol and are what the fake game
models.

Calls from SQF into the extension:

- The reply buffer is 20,480 bytes, so a reply carries at most 20,479. The engine's documentation
  says 10,240; the extension uses the size the engine passes on each call and never assumes one.
  Larger results are sent in chunks.
- A call blocks the game. Calls of 1,100 and 3,000 ms still returned their result, with error
  code 301 in the array form, and the engine logged `Warning: <n> ms spent in callExtension`. A
  900 ms call returned error code 0 and logged nothing. The engine's documentation puts the
  threshold at one second. So a call only enqueues or dequeues, and the pipe's reads and writes
  happen on the extension's own thread; the one exception is the first call, which creates the
  pipe.
- The array form took 2,048 arguments; 2,049 returned an empty result with error code 201. From
  SQF to the extension, a 10 MB string argument arrived with its full length. In the plain form
  1 MB arrived with its full length and a 10 MB string lost its content, so requests use the
  array form. The probes counted bytes and did not compare content.
- String arguments arrive wrapped in double quotes, and the spike read them back correctly by
  stripping the pair and halving doubled quotes inside. A number does not arrive as plain digits
  when it is large: SQF prints 1,000,000 as `1e+06`, and an integer parser rejected the argument.
- Calling an extension that is not installed returns an empty string in the plain form and an
  empty result with error code 404 in the array form.
- The engine loaded the extension on first use, which was a `preStart` function, and logged one
  load per process in every run.

Callbacks from the extension into SQF:

- The extension calls the engine's callback from its own thread, and the `ExtensionCallback`
  mission event receives it on a later frame. A request sent this way and answered through a call
  took about 3 ms end to end at 350 frames a second, the same as polling from `EachFrame`.
- The engine queues 100 callbacks. Each accepted call returns the number of free slots left, from
  99 down to 0, and a call made while the queue is full returns -1 and is discarded. The queue
  drains 100 a frame, so an extension that retries a refused callback a millisecond later
  delivered 500 in five frames.
- Callback data of 10 MB arrived with its full length.
- **An accepted callback is not a delivered one.** With one callback sent each second, some that
  the engine accepted while the game was changing state never reached a handler: one going from
  Eden into a preview, and one coming back from the debriefing to Eden in each of two runs. The
  spike did not find out why; a callback that drains on a frame with no handler is the likely
  cause. Where no handler ran at all, callbacks stayed queued until the queue filled. A request
  therefore needs its deadline and its indeterminate outcome even on this path.

Where the addon can run. In most changes of state the spike saw, handlers added earlier stopped
and new ones were numbered from 0 again, so the addon adds its handlers on every entry below. The
exception seen was a preview left by closing its display, whose handlers kept running in the
debriefing. `ExtensionCallback` and `EachFrame` polling each served requests in every state
marked yes.

| State | Entered through | Handlers work |
|---|---|---|
| Game start | `CfgFunctions` `preStart` | No. The extension loads, but no frame runs yet |
| Main menu with its background scene | `preInit` of the scene's mission | Yes |
| Main menu without one (`-skipIntro`, `-world=empty`) | the menu display's `onLoad` | No. Nothing runs per frame, and scheduled script does not start |
| Eden, mission opened from the command line | `Cfg3DEN` `onMissionLoad`, then `onMissionNew` and `onTerrainNew` | Yes |
| Preview, started with `do3DENAction "MissionPreview"` | `preInit`, then `Cfg3DEN` `onMissionPreview` | Yes. The editor's handlers stop |
| Debriefing, after `endMission` in a preview | the debriefing display's `onLoad` | Yes, once added again there. Without that the bridge stayed silent and callbacks queued |
| Eden again, after closing the debriefing display from SQF | `Cfg3DEN` `onMissionPreviewEnd` | Yes |

#### Script errors

A second spike added a `ScriptError` mission event handler beside the other two and sent about
fifty requests that fail or return `nil` in different ways, most of them once, in Eden. A short
set was repeated in a preview, the debriefing and Eden again.

What the handler receives. Six arguments: the error message, the script's file, the line, a
position, the source text of the script the error is in, and the call stack. For code compiled
from a string the file is empty and the source text is the whole string. The position is the
engine's own number: in these all-ASCII cases it was the character offset at which the log's
`Error position` excerpt starts, which is the failing command for a runtime error and the point
the parser gave up for a compile error. Text with multi-byte characters was not tried. The stack
held each caller's file, line and local variables for called code, one frame for a spawned
script, and nothing for an `EachFrame` handler, in the one sample of each that was read. It
grows with the request: for a 51 KB request the stack printed as text was 265,027 characters.
The addon keeps the message, file, line and position and does not copy the stack.

When it arrives. For an error in code the request called, the handler ran before the failing
`call` returned: in the game's log its line sits between the engine's own error lines and the
line the addon writes after the call. For code the request left running it arrives when that
code fails: the same frame for a `spawn`, the next frame for an `EachFrame` handler, a second
later for a spawned script that waits a second. Every handler added in the current state fires,
so three registrations meant three events per error. The table counts events at one handler.

| The request's code | Event | The log | What the code returned |
|---|---|---|---|
| `1 / 0` | `Zero divisor` | the same error | `inf`, and the statements after it ran |
| `[] select 5` | `0 elements provided, 6 expected` | the same | `nil`, and the statements after it ran |
| `1 + "a"`, an uncaught `throw`, `fromJSON 5` | one event | the same | nothing: the error ended the request's code and the addon function that called it. In the first run no reply was sent; later runs replied "aborted" as described below |
| Text that does not compile, as the request itself or passed to `compile` | two events with the same message | two copies of the error | `nil` when called |
| `_undefined + 1`, and an undefined global | **none** | **nothing** | `nil` |
| `[] spawn { _undefined + 1 }` | `Undefined variable in expression`, after the request returned | the same | the request's own value |
| `[] spawn { 1 / 0 }`, an `EachFrame` handler that fails | one event, after the request returned | the same | the request's own value |
| `[] select 5; 1 / 0; "after both"` in one scope | one event, for the first error only | one error | `"after both"` |
| The same two errors in separate `call { }` blocks, or one error on each of three loop passes | one event each | one error each | the trailing string |
| `try { [] select 5; "x" } catch { ... }` | one event; the `catch` block did not run | the same | `"x"` |
| `try { throw "boom" } catch { ... }` | none | nothing | the `catch` block's value |
| `isNil { [] select 5 }` | one event | the same | `true`, as for `isNil { nil }` |
| `nil`, `hint "x"`, `if (false) then { 1 }` | none | nothing | `nil` |

Which signals tell an error from a legitimate `nil`. In the cases tried, only the event and the
log did. The return of `call compile` was `nil` for `[] select 5`, for text that does not
compile and for a legitimate `nil` alike. `isNil { [] select 5 }` and `isNil { nil }` both gave
`true`. In the one case of each tried, `try` and `catch` caught what a script threw and not an
engine error. Neither the event nor the log showed an undefined variable read in unscheduled
code, in three cases; `isNil` and `try` around such a read were not tried. In one of the three
the code went on to return a non-nil value, so the result need not be `nil` either.

Attributing an error to a request. The addon notes the number of events before it calls the
request's code and after. The spike ran this beside a spawned script raising an error every
20 ms, and again beside an `EachFrame` handler raising one every frame. Each time, 100 requests
that raise no error each counted none and 100 that raise one each counted one, half over each
delivery path. That is 400 requests and 3,843 errors from the other scripts, none of which was
recorded while a request ran. The likely
reason is that a request runs unscheduled, inside one frame, and the engine runs nothing else
until it returns; the spike observed the result and did not test the reason further. All 400
returned normally and ran from the callback or the `EachFrame` handler. Not tried: a request
whose code spans frames, and a request run from scheduled code. The spike's debriefing display
also polls from a spawned loop, and a request that loop served would have counted no events at
all, because the loop has no handler of its own to count through; none of the recorded requests
was served by it.

The game's log gave the same separation on the same requests when the addon wrote a line before
and after the call: no error from the other scripts fell between a request's two lines. A log
range taken by time from outside the game cannot do this, because the other scripts' errors
were written in the same second. The event is preferred to the bracketed log because it needs
no parsing and no file read; the log's text carries one thing the event lacks, a printed excerpt
of the code around the error.

Errors that arrive after the request returned have no request to belong to. Their source-text
argument was the whole text of the request that compiled the code, in the six cases tried,
including a function stored by the request and called a second later. That could match them to
a request, but text passed to `compile` inside a request reports only its own text, so the match
is not reliable and `exec` does not use it.

An error that ends the script. Some errors ended not only the request's code but the addon
function running it, so the line that sends the reply never ran and the client timed out. The
spike's fix is the one the addon uses: mark the request as running before the call, clear the
mark after, and when the `EachFrame` handler next runs and finds the mark still set, reply that
the request was aborted, with the errors recorded while the mark was up. Nine aborted requests
were answered this way. Their error window is wider than a returned request's: it stays open
from the error until that handler runs, so an error another script raises in between would be
counted against the request. The spike did not run aborting requests beside other scripts'
errors, and the addon says in an aborted reply that its list is less certain. The spike's
aborted replies also counted every handler's copy of an error (3, 2, 1 and 1 for the same
request in four states); the addon counts through one handler on both paths. The spike could not
tell beforehand which errors end the script: a wrong argument type did for `+`, `find` and
`fromJSON`, and did not for `toJSON`.

Per state. The event fired in Eden before any preview, in a preview, in the debriefing and in
Eden afterward, with the same results for the four cases repeated there. In each state only the
handlers added on entering it fired, so the `ScriptError` handler is added on every entry in the
table above, like the other two. This was one pass through the states.

#### A window that is not in front, and a paused game

The bridge kept answering in every case tried. Two launches with default options and one with
`-noPause` each covered the game, in Eden and in a preview, with a topmost window from another
process that took the foreground, and then minimized the game's window. The numbers are from
one pass of each. An earlier pass of each counted polls by the extension and not frames; it
shows the same pattern except as noted below. The frame rate in front was 118 in these passes;
one sample in an earlier launch read 348, a difference the spike did not look into.

| | Frames a second | `isGamePaused` | Mission `time` | Round trip, medians of 9 |
|---|---|---|---|---|
| In front | 116 to 118 | false | advances | 5.6 to 7.0 ms |
| Covered or minimized, default options | 19 | true | stands still | 9.1 to 11.2 ms |
| Covered or minimized, `-noPause` | 58 or 59 | false | advances | 8.1 to 10.4 ms |

- Both delivery paths answered throughout, the engine kept accepting the once-a-second
  callback, and everything returned to the first row when the window was restored.
- So a game started without `-noPause` can answer the bridge while not running the mission. A
  scenario test waiting on something the mission does would time out. The launcher passes
  `-noPause`, and `status` reports `isGamePaused`, which is the signal to use: who holds the
  foreground is not.
- Not holding the foreground did not always pause the game. In the first default pass another
  program held the foreground from the start, the game in Eden reported itself focused, was
  not paused, and its mission `time` advanced; covering it changed nothing. Minimizing it then
  paused it. In the other three default cases covering paused it.
- The pause menu pauses the same way with the game in front. Opened in a preview, it left
  frames at 118 a second and the bridge answering, while mission `time` stood still. A spawned
  `uiSleep 1` returned while the menu was open; a spawned `sleep 1` had not returned four
  seconds on, and had by the first check after the menu closed. So the addon's own waiting
  never uses `sleep`.
- With default options, the first `screenshot` after minimizing returned `true` and wrote no
  file, in all four cases; the second, some seconds later, wrote one, and the one opened showed
  the scene. With `-noPause`, in the pass checked, both were written. So the capture command
  confirms that a new file appeared, not one left by an earlier capture, and never trusts the
  command's `true`.

Not tried: a person switching windows with the keyboard, a locked desktop, and a display that
has gone to sleep. In exclusive full screen, the mode a new profile starts in without `-window`,
`exec` answered and `stop` closed the game normally, with the game in front; covering it was not
tried.

A series of requests drove the whole loop with nobody at the keyboard: start a preview from
Eden, end the mission, close the debriefing, and, back in the editor, start a second preview.
Starting the game with a `mission.sqm` path as an argument opens that mission in Eden. The first
reply from Eden came 16 or 17 seconds after the launch command in five timed runs.

In one run on 2.22.154089, saving a mission that Eden opened from a command-line path rewrote
`mission.sqm` synchronously in the same folder outside the profile's missions directory. No
other file changed. The mission asked for text output with `binarizationWanted=0`. The game's
reported path was lowercased. The workspace code compares Eden's confirmed path
case-insensitively on Windows.

After 13 launches the profile directory held ten log files, so the game appears to delete older
ones. The rule was not looked for.

#### The production bridge in the game

The production extension and addon first ran in game version 2.22.154089, started by `launch`
with only the bridge mod and the fixture mission. `status` reported a compatible addon in Eden,
and `launch`, `status`, `exec` and `stop` worked end to end, from a shell and from an ssh login.
The game suite ran the 25 wire cases that can be driven there, and all passed: malformed and
wrong-version requests, a request bound to its hello, connection and generations, an expired and
a negative budget, a 60,000-byte literal with Unicode split across engine buffers, and exec in
Eden, a preview and the debriefing. No change to the addon, the extension or the wire protocol
was needed. What the run added:

- **Generations.** The game generation held for the life of the process. The editor generation
  rises by more than one per transition: it was 2 at the first reply and 4 once the mission had
  opened, then rose by 3, 2 and 2 across Eden to preview to debriefing to Eden. A new mission
  made in Eden raised it by one. Clients must compare it for equality and never count with it.
- **A request straight after the first reply of a launch is rejected**, with nothing run, because
  the editor is entered again while the mission opens. This is why `launch` waits for two
  answers that agree.
- **Error positions count bytes.** The same error after `"ascii"` and after a three-character
  non-ASCII literal was reported at byte 8 and byte 12 of the script.
- **A returning call keeps its errors.** `[] select 5` completed with nil and one error;
  dividing by zero completed with a value and one error; a compile error inside `compile` was
  reported twice; an uncaught `throw` aborted with the thrown value in the message.
- **Numbers.** A whole number of seven digits came back with all its digits as a top-level value
  and as `1.23457e+06` inside an array. Values an agent needs exactly should be formatted in the
  script.
- **A preview's clock.** `endMission` issued while a preview's `time` was still 0 showed no
  debriefing and left the preview paused. The suite waits for `time > 0` first.
- **Paused states answer.** The debriefing is paused throughout, and `status` and `exec` still
  answered. `status` also reported paused for a moment after entering Eden or a preview.
- **The main menu.** A game started without a mission, with the menu's background scene, has no
  pipe, and `status` says so at once. At the main menu reached by closing Eden the pipe at first
  still accepted a connection and nothing answered, so `status` waited out its time limit: the
  menu's display stays loaded under Eden and its load event, where the addon suspends, does not
  fire again. Eden's own display raises an unload event when the editor closes and at no point
  of a preview, so the addon now stops its pipe server there, and `status` says unavailable at
  once in both cases.

Not checked: a mission started outside the editor, which is reached only from the main menu; the
main menu without a background scene at startup; and delivery by polling after a missed wakeup,
which the production build cannot be made to miss.

#### Game data in the game

Measured in game version 2.22.154089 with only the bridge mod loaded, unless a line says more.

- **A classes dump** of 8,939 classes and 1,500 addon names took 1.8 to 1.9 seconds and 2.2 MB.
  A page of 128 classes with 8 properties took the engine 2 to 3 ms.
- **Config reads.** `count` and `select` on a config class cover its own properties and classes
  in config order and nothing inherited; an inherited property still reads through the class. A
  path matches whatever its case and the engine answers in the config's spelling.
- **Identity.** `getLoadedModsInfo` gave every mod a 40-character hash except the base game's
  entry, and the same values on a second launch. Tiny mods made for the probe, loaded from a local
  folder, had hashes too, and changing one's content changed its hash.
- **A relaunch** with the same mods reported `match`. Rebuilding the bridge mod from unchanged
  source at a later commit changed its hash, so the dump reported `differs`. HEMTT had stored the
  commit in the PBO; `scripts/build-windows` now packs a copy of the addon sources outside the
  repository, and two of its builds at different commits are byte-identical. That the game then
  reports the same hash is not yet checked: build at two commits, launch each, and dump; the
  second dump should report `match`.
- **Load order.** Two probe mods set the same config value with no dependency between them. The
  engine listed them in the reverse of the order given and the same mod's value won in both
  orders. The fingerprint still keeps the order, which can report `differs` for a modset whose
  config is the same; the cost is a two-second dump.
- **Named locations.** Stratis's config names 41 places, each with a name, a type, a position of
  two numbers, two radii and an angle; dumping them took 51 ms. `nearestLocations` returned those
  and 1,408 generated height points of type `Mount`, which the dump leaves out. VR names none.
- **What else a terrain can give**, measured on Stratis and not built. Roads: 2,635 segments; a
  whole-map `nearRoads` took 292 ms, too long for one frame, and a 500 m radius under 1 ms;
  `getRoadInfo` gave type, width, both end positions and whether it is a bridge, 500 segments in
  1 ms. Heights: 16,641 samples of `getTerrainHeightASL` (a 129 by 129 grid) took 23 ms.
  Buildings: `nearestTerrainObjects` returned 95 within 2 km in 102 ms, and all 6,056 terrain
  objects within 500 m in 3 ms. Each can be paged by map cell.
- **Functions.** The functions library keeps its list, and each function's record, as code that
  returns the value. With only the bridge mod loaded the list held 1,814 names. Every file path
  but three lay inside one loaded addon's prefix as `allAddonsInfo` reports them; the three are
  bare file names. 1,768 files were read, all under `a3\`, and 46 were not: the bridge's own 43
  and those three. Of the files read, 1,339 began with a comment, 428 with code, and one comment
  ran past 4,096 characters. `configSourceModList` named the bridge's mod for 2 of its function
  classes, so it does not tell a mod's function from the game's. The dump took 3.7 seconds and
  0.8 MB; one file read took at most 1 ms. The library records a game function's path without a
  leading backslash, and `loadFile` of such a path returned a file of that name from the open
  mission's folder; with a backslash in front it returned the game's.
- **What Eden lists** was taken from config scope and not compared with the asset browser's tree.
  `mil_dot` has scope 1 and Eden offers it, which is why a marker counts as listed from scope 1.

#### The lap's operations in the game

The typed operations and their commands ran in game version 2.22.154089 on a copy of the fixture
mission. The game suite passed with 54 cases run there. What the game showed:

- **Saving.** A mission opened by its `mission.sqm` path from a folder outside the profile's
  missions directory is saved back into that folder. The save action returned nothing, raised
  Eden's mission-saved event inside the call, and opened no dialog. Only `mission.sqm` changed,
  rewritten as text (the fixture is not binarized). `save` therefore counts that event in the
  addon, reads the count just before and just after the action, and compares the file's size,
  time and SHA-256 from before and after. It reports the three facts apart.
- **Attributes.** The engine's write command returned true for every write tried: an attribute
  that does not exist, a number written to a name (held as an empty string), a skill of 2 (held
  as 1) and a rotation of 400 degrees (held as 39.99998855590820312500). A position of
  4000.123456 was received and held as 4000.12353516. The read-back, not the return value, is
  the evidence, which is what `edit` reports. An entity ID that names nothing reads as -1.
- **Screenshots.** With a profile directory set, the file lands under
  `Users/<profile name>/Screenshots` below it, as a whole PNG within three seconds. A name with a
  subfolder works with either slash.
- **A preview.** Ending a preview and closing its debriefing took 2.4 seconds, and starting one
  2.1 to 2.6 seconds including the wait for the mission clock. Eden's preview event carries no
  data the addon needs; the addon counts it.
- **Another script's errors.** A spawned script that raised a real error, on the calling frame's
  scheduler pass and one second later, left the `exec` that spawned it and every later `exec`
  reporting none observed. The errors were in the game's log, where `log --errors` finds them.
- **Mission files.** In six runs of one game version, the game held `mission.sqm` and `description.ext` against writers, renames
  and deletion from the moment Eden opened the mission, and `init.sqf` from the first preview.
  Opening another mission released nothing; only the process exiting did. File patching made no
  difference. New files could be added to the folder. A sync that swaps files in the open folder
  therefore cannot work in a running game.
- **Opening a mission from script.** In nine tries in the same version, `load3DENScenario` took only `missions\<folder>.<terrain>`
  from the profile's missions folder. A path, `..` and a bare folder name were refused or raised a
  script error. For a name it accepted it returned true at once and loaded after the calling
  script ended, with no dialog, dropping unsaved changes without a prompt. A directory junction
  in the missions folder worked: Eden opened it, reported the junction's path, and saved into the
  folder it points at. A name the game has opened keeps leading to the folder it first pointed
  at, so each copy needs a name of its own.
- **What a preview runs.** A preview had an attribute change that was never saved: it runs the
  editor's memory. After Eden opened a new copy, the preview ran that copy's `init.sqf`, a script
  the copy added, and its `description.ext`.
- **Knowing Eden has unsaved changes.** The addon counts Eden's own events. An attribute change,
  an undo, a redo and a mission attribute change each raise one; a save raises only the save
  event. A preview raises one history change as it starts, which the addon leaves out. Ending a
  preview re-adds every entity, so entity added and removed events are not counted. On the frame
  a preview ends Eden also reports a new parent for each waypoint, which the addon leaves out
  too; it counts a parent change at any other time.
- **Eden entities.** `scene`, `place`, `delete`, `group` and `waypoint` ran on a copy of the
  fixture, whose terrain is flat at 5 meters above sea level.
  - Eden lists triggers and logic apart from objects, a marker as its name and a waypoint as a
    group and an index. The handlers read each kind from the list Eden keeps it in.
  - The position attribute holds height above terrain for objects, triggers, logic and waypoints,
    and height above sea level for markers and comments, which the read handler converts. A
    created entity read back exactly the position asked for. A soldier loaded from a mission file
    at y 4000 on the ground read back y 3999.95 and height -0.00143909.
  - A new entity's ID resolved in the script that created it, and a deleted one read as -1 in the
    script that deleted it. One undo restored the entity under its old ID in its old group.
  - The editor checks no attribute write. It reported success for a name no attribute has, held
    uninitialized numbers for an array of the wrong length, and held its first value for a word
    outside an attribute's list. `trigger` therefore checks values in Go before sending, and the
    fake game holds what the game was measured to hold. Several writes in one request are read
    back after the last, so a name written twice reports its final value both times.
  - A trigger configured only through attribute writes fired in a preview: activated by the west
    side around a west unit it ran its statement, while one waiting for the east side in the same
    place and one 600 meters from any unit did not. The lap repeats this on every run. A
    repeating trigger with a 2 second countdown activated 2.6 seconds into a preview, deactivated
    when the player left, and activated again on return.
  - The editor stores a connection under any name between any two entities, a made-up name and
    a trigger owner joining two units included. The connect handler therefore takes one of three
    connections and checks each end's kind against a table generated from Go. A connection is
    listed from both ends, a second owner on a trigger replaces the first, and removing a
    connection that is not there does nothing.
  - In a preview a unit whose first waypoint was tied to a trigger stayed at it, with the second
    waypoint 100 meters away, until `exec` made the trigger's condition true, then moved on. A
    trigger owned by a unit standing outside it did not fire while another unit of the same side
    stood in it, and fired once the owner was moved in. The trigger had no side activation, so the
    firing is what shows the connection works; the other unit shows only that an owner does not
    let its side fire the trigger. The suite's scenario steps repeat both.
  - The player is one unit attribute and playable another. Writing the first on a second unit
    cleared it on the unit that held it, so the roles handler reads who holds each before and
    after its writes. In a preview the player was the unit named, a playable unit was in
    `switchableUnits` and a unit left alone was not, and an object's init ran with `this` as the
    object. The suite's scenario steps repeat all of it.
  - The names the attribute commands take are the editor configuration's data entry for each
    attribute, or its property entry where it has none. `attributes` reads them from the loaded
    game, so nothing is stored in the repository and a mod's attributes appear. A module's own
    attributes are on its class: a Show/Hide module set through `edit` and joined to one unit
    with `connect sync` hid that unit in a preview and no other.
  - The mission's date, time and weather are mission attributes in a section named `Intel`. The
    command that writes them returns nothing and ignores a name it does not know, so the handler
    reads each one back and the reply has no accepted flag. Fog is three numbers: value, decay and
    base height, and a bare number left garbage. Rain follows the overcast unless a separate
    attribute forces it. A preview started on the date, at the time and with the overcast, fog and
    forced rain written, and the suite's scenario steps repeat it. A request may name the `Intel`
    and `Scenario` sections only: the editor keeps multiplayer settings and the user's own
    preferences in others.
  - A vehicle created as not empty came with the crew its class defines, each one an entity of
    its own in one new group, and the saved mission seated them. No connection or attribute seats
    a unit that already exists, and moving one in by script inside the editor was not saved. So
    `place --crewed` is the typed route, and an existing unit is seated by its init, which a
    preview showed working for a unit placed before its vehicle. The suite's scenario steps
    repeat both.
  - A preview changed nothing in the saved mission but the editor camera: its direction vectors
    came back with float noise of about 1e-7, so the next save differed with nothing edited and
    the workspace's revision moved. Entities, IDs and mission attributes were byte-identical.
    The noise came on the first preview after a load and went on the next, alternating; a camera
    set by script did not change. The editor sets the camera 2 frames, 0.8 seconds, after its
    preview-end event and not again in the next 10 seconds, so setting it back inside that event
    does not hold. So the addon keeps the camera before a preview and, on every frame for 3
    seconds after the preview-end event, gives a camera that still stands there and looks the same
    way to within the noise its kept vectors back. A save from Eden's own menu then kept the
    revision, after previews the bridge started and after one Eden's play action started; with
    the restore switched off, the first preview after a load left the camera changed and the same
    save moved the revision. A save through the bridge also gives the kept vectors back, and sets
    any other camera to itself, since a camera loaded from a file may not be at unit length and
    the engine brings vectors to unit length when they are set. A save or a load retires the kept
    camera, and a camera the user moved is left alone. The suite saves, previews, saves again
    through the bridge and then through Eden's menu, and requires the same revision.
  - Eden's first save after it loads a mission can change the file with nothing edited. A
    relaunch's first save wrote a car's angle of -0 as 0. A sync's first save wrote the mission's
    `sourceName` as the name of the link the copy was opened under, and the next launch's first
    save wrote it back as the folder's name. A preview alone changed nothing. So
    `launch --workspace`, `open`, `sync` and `restore` save once after Eden opens the workspace's copy,
    unless Eden holds an unsaved change, and report the revision after that save. The suite saves
    again after each sync and requires that nothing changed.
  - A height above terrain came back off by a 32-bit float rounding step of the heights above
    sea level it is derived from: 4.8e-7 m at 5.6 m, 3.8e-6 m at 37 m, 1.5e-5 m at 257 m, the
    same for a unit, a vehicle and a static object, and never on flat VR ground or on the horizontal axes. A unit placed inside a
    building or at sea was not moved. So `place`, `waypoint add` and `edit position` treat a
    height within 2^-10 m, the float step up to 16 km, as the height asked, and say so in a note.
  - Placing a soldier made one group; an empty vehicle made none. Moving a group's only unit into
    another group removed the emptied group.
  - A waypoint type was found whatever its case, and read back as the config spells it (`Move`).
    A type that does not exist created nothing. In a preview each group's route began with one
    more waypoint at its leader, ahead of those Eden held.
  - Each write raised the addon's change count: by 1 for a placement, a deletion and an undo, 2
    for a waypoint and 3 for regrouping one unit. A rejected write left it alone. Every write and
    `scene` were rejected during a preview.
- **A binarized save.** With "binarize the scenario file" set, the save wrote `mission.sqm` in
  the binary form. `save` reported its three facts as before, the workspace's revision changed,
  a preview of it was confirmed, a restore of its checkpoint opened in Eden, and `aarma check`
  read it.
- **The whole lap**, with the workspace steps, took 7.3 to 9.4 seconds in a running game.
  [The warm lap](lap.md) has every step.
- **One lap** on the fixture, without the workspace steps: change an attribute, save, start a
  preview, wait for a condition, capture a frame, end the preview and return to Eden took 6.9
  seconds the first time after a launch and 6.4 the second. The launch before it took 18.2.

#### Playthrough recording in the game

Measured in game 2.22.154089, in previews of a one-soldier VR mission.

- **The game's report cannot keep the record.** `diag_log` cut every line at 1,021 characters.
  The profile directory held exactly 10 report files: the game deletes all but the newest 10,
  and an agent's session starts the game more often than that. A line's timestamp has no date.
- **Chat.** The `HandleChatMessage` mission event fires in a single-player preview for
  `systemChat`, `sideChat` and `globalChat`, with the channel, the sender's label, the text and
  the speaking unit. The player's Chat key opened no chat line in a single-player preview.
- **Events.** `EntityKilled`, `Ended` and `ScriptError` fire on the mission; `GetIn`, `GetOut`
  and `Engine` on a vehicle; `WaypointComplete` and `CombatModeChanged` on a group;
  `TaskSetAsCurrent` on the player. `BehaviourChanged` is not a group event, so behavior is
  sampled. `EntityCreated` also fires for dropped-weapon holders, and `KnowsAboutChanged` fired
  18 times in 20 seconds for one group; neither is used. A unit killed with `setDamage` names
  itself as its killer.
- **Identity.** `hashValue` gives every unit and vehicle a short text of its own that stayed
  the same across calls, and a unit created after a deletion got a new one. It does not tell
  groups apart: the first group of every side has the same one, and a rename keeps it. `netId`
  is different for every group, so a group's ID is its `netId`. `str` of a vehicle with no
  variable name is not stable.
- **A failure stops the clock.** A mission that calls `failMission` in the frame the player
  dies pauses there: `time` stood still, display 58 was open and frames went on. A recorder
  that samples only by the mission clock writes nothing after the death, so `missionEnd` is
  read every frame.
- **Radio messages.** A played mission's `chat` events included radio messages with empty
  text, which are recorded as they are.
- **A whole recording.** Two previews driven by script recorded every kind of line from `open`
  to `close`. In one the mission ended as a win. In the other the player died and `failMission`
  followed 4 seconds later: the recording held `mission_end` `KILLED` with the failed flag
  false, then `mission_end` with it true, and read as a loss.
- **The bridge's own ending.** `mission_end` over the bridge calls `endMission`, which raises
  the same `Ended` event a completed mission raises. The addon writes `bridge_end` first so the
  reader can tell them apart.
- **The feedback box.** With the box open the mission clock advanced from 25.9 to 30.1 seconds
  and `isGamePaused` was false. The box was opened and submitted by script.
- **Feedback screenshots.** With the box opened by script, the engine wrote PNGs of the opening
  scene and a different scene after the player turned while the box was open. Neither showed the
  box. On a 1024 by 768 managed profile, four screenshot files had write timestamps 127 to
  141 ms after the request. The updated addon attached the opening view in tests with and without
  a watcher, even though the player was turned before submitting each message.
- **Cost.** Opening a recording took about 1 ms on the game's thread, once per mission. In a
  mission of 3 units and one helicopter, a player sample cost 0.047 ms, the 2-second samples
  0.165 ms and the 5-second samples 0.133 ms a call, each including its extension calls. An
  earlier measurement of reading and formatting 61 units cost 0.317 ms a call.
- **The suite.** `aarma game-suite` passed with a step that checks the recording of its
  scenario test, and `scripts/check-recipes` passed, both with the recorder loaded.

- **Live play.** A watch started in the editor printed nothing, then followed a preview from its
  first line to `mission_closed`. A request and a note typed through the box with the watch
  running were shown as `aarma request sent:` and `aarma note:` and recorded as watched; a
  request typed 62 seconds after the last watch was shown as `no agent is watching` and
  recorded so. `exec` ran 50 times beside a running watch, none refused, at 49 ms each.
- **Say.** `HandleChatMessage` ran inside the chat command, before it returned. It ran for the
  player's `sideChat`, a friendly unit's `commandChat`, an enemy's `globalChat` and
  `systemChat`. It did not run for `groupChat` by a unit of another group, `vehicleChat` of a
  vehicle the player was not in, an enemy's `sideChat`, or a headquarters' `sideChat` and
  `commandChat`. Each of eleven lines spoken with `say` was in the recording once. A 2-second
  WAV written into the mission folder during the preview read 2 seconds through `soundParams`
  and a missing file 1; the game held the file until it exited. `regexMatch` matched whole
  strings only and ignored case, and `count` gave a string's bytes. `regexReplace` took `&` in
  a replacement as itself, so the direct channel's escape gives the subtitle the markup it
  expects; the subtitle's text could not be read back from any display.
- **What a side knows.** A side's `knowsAbout` of a rifleman it saw at 60 m rose from 0 to 4
  after 7 seconds and stayed at 4 for the 200 seconds measured after it moved 3 km away, while
  `targetKnowledge` kept where and when it was last seen. Five shots from behind a wall raised
  it to 1.35 at 40 m, with an error margin of 44.5 m, and not at all at 150 m or 400 m. A read
  of `knowsAbout` cost 0.0003 ms and of `targetKnowledge` 0.0007 ms, for one unit each.

Not checked: how a line spoken with `say`, the direct channel's subtitle and the box's title
look on screen, since a screenshot shows the scene without them and no person has looked;
whether a key press opens the feedback box, since nothing in the test setup can
press a key; a mission started outside the editor, which the bridge cannot reach; a saved and
loaded mission; and frames a second with the recorder on and off in a large mission.

#### A second camera during live play

A script can create and aim another camera during a running mission in Arma 3 2.22.154089.
The test created its camera and props at runtime in a stock VR preview using the original
mission file. It tried two ways to capture the image.

- **Picture-in-Picture.** With PiP set to High, the camera showed a second angle on a TV prop
  placed in the scene. The TV stayed blank with PiP disabled. With the camera running and no
  prop in view, `screenshot` still took the player's view. A picture control could hold the
  texture, but the engine PNG omitted the control. The PNG showed the feed only when the TV
  was in the player's view. The engine listed one `screenshot` command, which takes a filename.
  Across 120 frames per condition, median frame time was 2.5 ms without the second camera and
  3.0 ms both with a camera alone and with a picture control. The player kept moving by script,
  the mission clock advanced, and the game reported focus throughout.
- **Switching the main view.** Activating the camera, requesting the screenshot and restoring
  the player's view in one frame captured the player's view. Leaving the camera active for one
  frame captured the second angle with heavy blur. Two frames gave a clearer image, including
  with PiP disabled. The game stayed focused and unpaused. In the PiP High trials, the player
  also kept moving by script. The gap between frame callbacks around the capture was 105 to
  135 ms across the four switch tests with PiP High. A plain screenshot with PiP disabled had
  a 102 ms gap. The tests sampled the engine's frames, so they give no count of frames displayed
  on a monitor or of missed input.

The tested screenshot paths need either a visible prop or a main-camera switch to include the
other angle.

## Operations

First cut. Names are placeholders.

| Toolset | Operation | Purpose |
|---|---|---|
| core | `launch`, `stop`, `status` | Start the game at the main menu or with a mission open in Eden, stop it, report what is running and whether the bridge is ready |
| core | `exec` | Run SQF; return value, logged errors, optional check |
| core | `wait` | Block until an SQF condition holds or a time limit passes |
| core | `preferences` | Print the user's mission-making preferences, a Markdown file in `aarma` under Local AppData, or append one. Agents read them before building and follow them unless the request for a mission says otherwise |
| core | `playthrough` | List recorded playthroughs and read one: its header, the player's feedback with the events around each message, a filtered page of its timeline, its script errors; prune old recordings. Reads files only, so it works with the game closed |
| core | `playthrough watch` | Follow a recording while the game writes it: its events as JSON lines, with filters, two derived signals and a cursor for polling. Tells the game an agent is watching |
| core | `say` | Speak one line in the running mission as a unit or a side's headquarters, on a channel, with an optional sound file from the mission's folder |
| core | `log` | Read or search the game log from a cursor; list script errors since a point, which is where errors raised after an `exec` replied are found |
| core | `screenshot` | Capture the game's rendered frame |
| eden | `scene` | Read entities: filtered, paged, with positions, bounds and overlap findings |
| eden | `place`, `edit`, `delete` | Create and change entities by coordinates or relative to another entity; return measured results |
| eden | `group`, `waypoint` | Join units into groups, give groups routes, read routes back |
| eden | `look` | Point the editor camera at an entity or position, capture, restore the camera |
| eden | `sync`, `save`, `checkpoint`, `restore` | Open a new copy with edited script, sound and conversation files; persist the mission; copy it; reopen a copy |
| eden | `preview` | Start and end a single-player preview from the editor |
| test | `test` | Run a scenario test and return a verdict record |
| knowledge | `dump` | Read game data from the running game into the user's cache |
| knowledge | `find`, `classes` | Search the dumped classes by name, kind, side or faction; show one class |
| knowledge | `terrain` | List a terrain's dumped named locations by name, type or distance from a point |
| knowledge | `functions` | Show a dumped game function's file and header, or list functions by name |
| knowledge | `music` | List installed music tracks from a dump, filtered by name or mood |
| knowledge | `wiki`, `notes` | Look up reference and notes |
| offline | `check` | Run the offline checks on a mission folder |
| offline | `voice` | Install the pinned speech engine, list voices, speak one line, or build a dialogue file into sounds, a conversation file and a manifest |

`wait` runs its condition again and again from the CLI and is not an operation of the bridge: a
wait inside the addon would end at every change of game state, which is what most waits are for.
Its condition therefore must change nothing, and one that is true for less than a poll interval
can be missed. `test` is built on the same polling and has run against the fake game only.

The core and Eden commands support a first editing pass. `scene` reads entities by Eden ID and
filters by kind, direct layer, name, or area. `place` takes absolute coordinates above terrain.
`edit` changes one named attribute, `delete` verifies absence, and `group` and `waypoint` return
the changed memberships and routes. Each write acts on Eden's in-memory mission and reads it back.
The wire cases exercise the expected engine behavior. Bounds, overlap findings, relative
placement and `look` remain future work. When the game refuses a class, `place` adds
what the classes dump knows: no such class, or a class of another kind. It suggests no class in
its place.

Two reads carry game data. `game_info` returns the game's version, build, language, open world
and loaded mods, as the engine reports them. `config_classes` returns one page of the classes
directly inside a config class named by a path of class names, with the properties asked for;
the request carries names and numbers, never script. The handler bounds each page by rows,
entries examined, bytes and milliseconds, and cuts long text and arrays with the cut marked. Go
checks that every page continues the one before, so a dump cannot skip or repeat a class, and
sends every page to the game process that gave the identity. Which class is placeable, which
kind it is and how its names resolve are in Go.

`function_heads` pages the game's list of registered functions the same way and returns, for a
file shipped with the game, the first characters of its text. The request carries a name prefix
and numbers. Deciding which files ship with the game is in the handler, because it is the rule
for what the addon may open; finding the comment in the text is in Go.

Scene pages advance by Eden ID, so a deletion behind a page cannot move a later entity earlier.
Area and name matching and the CLI page limit are in Go. The addon projects only a bounded batch
of engine records. A route uses waypoint order and resumes after a waypoint ID. A command pins the
game and editor generation across its requests. Separate CLI calls read the live editor, where
an edit can change what a later page contains.

`wait` runs its condition again and again from the CLI. A wait inside the addon would end at every
change of game state, which is what most waits are for. Its condition must change nothing, and a
condition that is true for less than a poll interval can be missed.

A **scenario test** is a file beside the mission: setup script, a list of named assertions each
with an SQF condition and a time limit, and optional camera positions to capture. `test` loads the
mission, runs time acceleration where the scenario allows, and returns for each assertion whether
it passed, when, and the log range and captures as evidence. This is the play-mode probe from
lesson 3, and it is what "the scenario works" means in this project.

[scenario-tests.md](scenario-tests.md) describes what is built: the file format, how an assertion
is decided, and the verdict record. It differs from the paragraph above in three ways. The test
file lives outside the mission folder, because the workspace's revision covers every file there.
Captures are not built. And a result is conservative: an assertion passes only when its condition
was seen true, or for a negative assertion was false at every sample through its limit, and a
condition that could not be evaluated is reported as unjudged, never as false.

**Spoken dialogue** is made before the mission runs and never talks to the game. `voice build`
reads a dialogue file, checks every line, and asks a backend for each line's audio: Kokoro through
the pinned sherpa-onnx program, or a program the user named in `voice.json` (`voice-backends`). It
writes the sounds, a `.bikb` conversation file that pairs each line's subtitle with its sound, and
a manifest of durations (`dialogue-file`); `sync` installs the first two (`sync-assets`). The
mission plays lines with `kbTell`. How the game resolves and times them was probed in a preview
and is recorded as probe cases in the conformance file. The speech engine's output is cached by a
digest of the backend's ID and the request, and the radio effect runs after the cache, so
changing the effect never speaks a line again. On Windows the pinned engine is sherpa-onnx's
static build: the shared build's program loaded the older `onnxruntime.dll` that Windows ML puts
in System32 instead of the one beside it, and crashed.

## Testing

[testing.md](testing.md) describes the suite. In short: component tests run the real CLI and
extension against a fake game in seconds and are the gate for everyday changes; a real-game suite
is run occasionally to observe how the game behaves; and a shared set of conformance cases, run
against both, carries what it observes back into the fake game. Logic is kept
out of SQF wherever it can live in Go, because SQF can only be tested in the game.

## Build order

0. **Spikes**, each answering one question before anything depends on the answer:
   - Done: the extension, end to end. A Go library built as a Windows DLL loads in the game,
     opens a user-restricted pipe, round-trips a request from a client run over ssh, calls back
     into SQF from its own thread, and lets the game exit cleanly. Thirteen launches, eight of them
     through the editor, a preview and back, produced no crash, so the Rust fallback was not
     needed. "What the engine does" has the measurements.
   - Done: the CLI, run from an ssh login, starts the game with a window through a one-shot
     interactive scheduled task, and a frame is captured with the engine's `screenshot` command.
     "Live bridge" has both.
   - Done: the `ScriptError` event reports the errors of a request's own code before that code
     returns, in Eden, a preview and the debriefing. In the cases tried it kept them apart from
     other scripts' errors and from a legitimate `nil`. It does not report an undefined variable
     read in unscheduled code. "Script errors" has the cases.
   - Done: a game whose window is covered or minimized keeps answering the bridge. With default
     options it paused the mission when minimized, and in most cases when covered; with
     `-noPause` it did not.
1. **One warm lap**, driven from the command line over ssh on a tiny fixture mission. Done:
   change an attribute, read it back, save, sync a script, preview that exact revision, check
   one named condition and its log range, take a screenshot, and return to the editor without
   restarting the game, twice. A lap in a running game takes 7.3 to 9.4 seconds, which is fast
   enough to be worth the rest; [The warm lap](lap.md) has the steps and the timings. The game
   suite repeats it.
2. **Eden**: the full read, place, edit, group and waypoint operations.
3. **Scenario tests.**
4. **Knowledge**: class and terrain dumps, notes with probes. The command-reference fetcher and
   its index, the notes, the classes dump, a terrain's named locations and the function headers
   are built; roads are not.
5. **Offline checks**, each admitted by the corpus test. The SQF lint and the structural rules,
   the class name rule among them, are built with no rule admitted yet.

Steps 4 and 5 do not depend on 2 and 3 and can be built alongside them.

## Open questions

- **A desktop nobody is looking at.** A covered or minimized game answered the bridge, but a
  locked desktop, a sleeping display and an exclusive full-screen mode were not tried, and
  those are the states an unattended machine is in.
- **An undefined variable in a request.** Nothing the spike tried reports it: no event and no
  log line. Whether a lint of the request's text before it is sent would catch it is not
  examined.
- **An aborted request beside other scripts' errors.** The abort reply's error list was not
  tested with another script raising errors on the same frame.
- **A game the user started from Steam.** The rule that the game can be started any way is
  unproven for Steam. Asking the Steam client to start the game with the spike's arguments
  started nothing in 35 seconds, for a reason the spike could not see. It needs a person at the
  desktop to test.
- **Connecting at the main menu.** The production addon serves supported game states only.
  `status` reports the bridge unavailable at the main menu, however it was reached. How the CLI
  takes such a game into Eden is undecided.
- **A mission played outside the editor.** The bridge's single-player mode has not run in the
  game: nothing the bridge can do reaches it.
- **How releases are built**, so a user can check that a binary matches a commit.
- **Mission files as text.** Placement goes through Eden first. Writing `mission.sqm` directly, or
  compiling it from a simpler checked format that agents write, is planned for after Eden-saved
  missions exist to learn the format from.
- **Time acceleration in tests.** Which scenario behavior changes under `setAccTime` is unknown.
