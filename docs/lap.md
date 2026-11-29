# The warm lap

Start with the [agent guide](agent-guide.md) or `aarma guide` to build and check a scenario.

The lap is the loop an agent repeats while it builds a scenario: change the mission, save it,
bring in edited scripts, preview exactly that revision, check one condition and its log range,
take a screenshot, and return to the editor. It runs without restarting the game. This page
records what the lap is, how long each step took in the game, and whether that is fast enough.

**It is fast enough.** A lap in a running game took 7.3 to 9.4 seconds. Restarting the game for
every lap would add about 24 seconds: 20 to start it and 4.5 to 5 to stop it. Of a lap,
about 7 are three waits on the engine that the lap cannot shorten: Eden reopening the mission after a
sync, the preview starting, and the preview ending. The commands themselves, the workspace's
digests and the bridge add about half a second together.

## The steps

Each step is one `aarma` command. `<ws>` is a workspace made with `aarma workspace create`.

| Step | Command | What it confirms |
|---|---|---|
| Start, once | `launch --workspace <ws>` | The game is in Eden with the workspace's mission open |
| Mark the log | `log --from-end` | Where this lap's log lines begin |
| Edit | `edit <entity> <attribute> <value> --workspace <ws>` | The engine holds the value it was given |
| Read back | `exec` | The same, read a second time |
| Place | `place <class> <position> --workspace <ws>` | Eden holds the new entity where it was asked to |
| Group | `group <group> <unit> --workspace <ws>` | The unit is in the group |
| Waypoint | `waypoint add <group> <type> <position> --workspace <ws>` | The group's route has the waypoint |
| Save | `save --workspace <ws>` | The game reported the save, the file changed, and the workspace's new revision |
| Sync | `sync <ws> <scripts folder>` | A new copy with the scripts is open in Eden, selected, and saved once so its revision is settled |
| Checkpoint | `checkpoint create <ws> <name>` | A copy of the revision to return to |
| Preview | `preview start --workspace <ws>` | The preview runs, and which revision it ran |
| Wait | `wait <condition>` | One named condition holds in the running mission |
| Log range | `log --search <text>` | The lines the mission wrote since the mark |
| Screenshot | `screenshot` | A whole PNG of the frame |
| End | `preview end` | The editor is back, in the same game process |

`preview start` also prints `preview_request_id` and `preview_origin`. Given
`preview end --request-id <id>`, the game ends the preview only if that request started it; the
suite's lap ends its preview this way.

`restore <ws> <checkpoint>` returns the editor to a checkpoint in about 2.1 to 2.7 seconds.

## Timings

Measured on game version 2.22.154089, on a desktop PC with a recent eight-core processor, a
discrete graphics card and the game on a solid-state drive, in a window at the game's default
settings with no other mod loaded. The mission is the fixture: one unit on the VR terrain.

The first table is the lap run by hand, one command at a time over an ssh login, so every step
includes starting the `aarma` process. "Cold" is the first lap after a launch and "warm" the
second in the same game. Two runs; times in milliseconds.

| Step | Cold | Warm |
|---|---|---|
| Mark the log | 36 - 43 | 25 - 26 |
| Edit | 60 - 65 | 57 - 65 |
| Read back | 41 | 33 |
| Save | 89 - 95 | 98 - 104 |
| Read the workspace's revision | 81 - 133 | 32 - 34 |
| Sync | 2137 - 2165 | 2152 - 2156 |
| Checkpoint | 27 - 38 | 27 - 29 |
| Preview start | 2697 - 2708 | 2164 - 2197 |
| Wait | 40 | 29 |
| Log range | 35 - 48 | 32 - 34 |
| Screenshot | 613 - 625 | 606 - 609 |
| Preview end | 2470 - 2508 | 2457 - 2480 |
| **Whole lap** | **8364 - 8570** | **7723 - 7757** |

Before the first lap, `launch` took 19.8 to 19.9 seconds to a bridge that answers from Eden.
After the last, `stop` took 4.6 to 5.0 seconds.

The second table is the same lap as `aarma game-suite` runs it, inside one process. Three runs.

| | First lap | Second lap |
|---|---|---|
| Whole lap | 7419 - 8025 | 7250 - 8259 |
| Sync | 2089 - 2122 | 2088 - 2095 |
| Preview start | 2236 - 2647 | 2098 - 3067 |
| Preview end | 2387 - 2390 | 2379 - 2422 |
| Screenshot | 574 - 590 | 578 - 582 |
| Every other step together | about 110 - 280 | about 100 |

Preview start varied most, from 2.1 to 3.1 seconds, and was not reliably slower on a first lap.

The suite's lap has since gained the place, group and waypoint steps, which the tables above do
not include. Its condition now also requires the placed unit in the fixture unit's group and the
new waypoint on that group's route in the preview. In four runs with them, a lap took 7.4 to 9.4
seconds; place (with naming the unit) took 39 to 48 milliseconds, and group and waypoint 33 to 42
each. The 9.4 was one lap whose sync, preview start and preview end each ran long: 2.5, 2.8 and
3.2 seconds.

The lap has also gained three trigger steps. It places three triggers and configures each with
`trigger`: one activated by the west side around the fixture's west unit, one activated by the
east side in the same place, and one activated by the west side 600 meters from any unit. After
the sync it reads the first one back from the reloaded mission, and in the preview it waits until
the first has set its variable, five seconds have passed, and the other two have not set theirs.
In two runs the three placements and writes took 126 to 135 milliseconds together, the read 17 to
18, and the wait 5.1 seconds, nearly all of it the five seconds, so a lap now takes about 11.5
seconds.

## What limits it

- **A sync costs two seconds because Eden reopens the mission.** The game refuses to let any
  mission file it has read be replaced while it runs, so edited scripts reach it as a new copy of
  the mission, which Eden then opens. A lap that changes no script skips the step.
- **Every sync leaves one more full copy of the mission.** `sync` prints the copy's size and how
  long the copy and Eden's load took: for the fixture, about 1.5 kilobytes copied in under 20
  milliseconds, then two seconds of loading. Copies share no bytes, so an Eden save into one
  never reaches another. Use `workspace prune <ws>` to see what can be removed, then add
  `--apply` to reclaim the space. Copies the game holds remain until it exits. An old copy
  that may hold unique saved work needs an explicit `--copy <id>` to discard it.
- **Save before a sync.** Eden's load drops unsaved edits, so `sync` and `restore` refuse while
  Eden holds any, unless told to discard them.
- **The mission's name changes when Eden reopens it.** Eden opens the new copy through a link in
  the profile's missions folder, and `missionName` is that link's name from then on. A script
  that depends on `missionName` sees a different value after each sync.
- **The log trails the mission.** The game writes its log some time after the script that logged.
  Once, a line was missing when the condition it accompanied already held, and was in the file
  two seconds later. A lap that reads the log right after `wait` should retry for a few seconds.
- **The timings are for a tiny mission.** Preview start and Eden's reopen both load the mission,
  so both will grow with it. They have not been measured on a large one.

## Repeating it

`aarma game-suite` runs the lap twice on a workspace it makes from the fixture, then restores the
first lap's checkpoint and checks that Eden holds the first lap's placed unit and nothing where the
second lap placed its own. It then runs the scenario steps: on units it places itself it builds a
route whose first waypoint waits for a trigger and a trigger owned by a unit standing outside it,
saves, reloads the mission, and in one more preview requires that the unit waits and the owned
trigger stays quiet for five seconds, then that both respond once `exec` releases them. The same
preview checks that the player is the unit the steps named, that a unit they made playable can be
switched to and another cannot, and that an init they set ran. It checks that the date, time of day,
overcast, fog and rain are the ones the steps set, that a car placed with crew has its driver, and
that a unit whose init seats it in that car is in it. It records each step's result and time under
`lap` in its verdict file. A failed step fails the verdict. The times are recorded and never judged.
