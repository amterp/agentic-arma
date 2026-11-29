# Author knowledge notes

Write a note when a specific observation about Arma 3 would change how someone builds or verifies a
mission. A note records a measured behavior or a claim supported by a cited source. Keep command
syntax in the local wiki index and modset or terrain facts in game data. Use your own words and leave
Bohemia Interactive wiki content and derived data out of the repository.

Add one JSON file per claim to `internal/notes/data/`. The CLI embeds these files when it builds.
Notes enter through review of the change that adds or updates them. Agent sessions never add notes
automatically.

| Field | What to enter |
|---|---|
| `version` | Format version `1`. |
| `id` | A lowercase ID with hyphen-separated words. Use it as the JSON file's basename. |
| `claim` | One observation, with the conditions where it was checked. |
| `game_version` | The version and build checked, such as `2.22.154089`. |
| `checked_on` | The date of the observation in `YYYY-MM-DD` format. |
| `source` or `probe` | At least one is required. A source identifies the evidence with a path or URL and a section, case or other locator. A probe states its modes, SQF and expected reply. |

A note holds one observation. Code for a whole job, such as creating a task or ending the
mission, is a [recipe](#write-a-recipe).

## Write a probe

Write short, deterministic SQF that finishes in one unscheduled bridge request and leaves the
mission and game settings as it found them. Name the supported modes in `modes`. Use `eden`,
`preview`, `single_player` or `debriefing` where the claim applies and you have verified it.
Use a source when a check needs a special extension, changes to the window, a mission transition
or other setup the probe command cannot arrange.

State the expected `outcome` (always `completed`), `script_errors` (`none_observed` or
`observed`), `sqf_type` and `value`. The value is the string returned by `aarma exec`. For a
claim about nil, make the probe return a concrete comparison and include a positive control
that would fail if the probe did no work. The malformed JSON probe checks that the malformed
input is nil and that a valid array still decodes.

```json
{
  "modes": ["eden"],
  "script": "isNil { fromJSON \"[\" } && { !isNil { fromJSON \"[]\" } }",
  "expect": {
    "outcome": "completed",
    "script_errors": "none_observed",
    "sqf_type": "BOOL",
    "value": "true"
  }
}
```

## Review a change

1. Read the primary evidence. Check that it supports the claim, its scope, the game version and
   the date. A citation must identify evidence another reviewer can read.
2. Read the SQF before running it. Check that it can run in every declared mode, leaves no ongoing
   scripts, and compares the claimed behavior to a concrete expected result.
3. Recheck executable evidence in the game. Use `aarma notes probe` from a build containing the
   change and compare the target build and mode in the result with the scope of the claim. The
   fake-game tests check the command's reporting. Engine behavior is established in the game.
4. If the result changes on a later build, preserve the conditions of the earlier observation.
   Narrow or update the claim and evidence through another reviewed change.

## Write a recipe

A recipe is reviewed mission script for one job: the files a mission would hold and a scenario
test that proves them in the game. Write the code and the words yourself. Name functions and
their arguments, and send the reader to `aarma functions` and `aarma wiki search` for the full
lists. Copy nothing from the wiki or from a game file.

Add one directory per recipe to `internal/notes/recipes/`, named by the recipe's ID:

| Entry | What it holds |
|---|---|
| `mission/` | The files as they sit in a mission folder: `.sqf` files, `description.ext`, and for dialogue a `.bikb` conversation file and its sounds. A sound is a generated tone of at most 1 MiB standing in for a voice, since no voice audio is committed; it is read and hashed byte for byte. Start the code from `init.sqf`, as a mission does. |
| `test.yaml` | A [scenario test](scenario-tests.md) that passes only if the code did its job. |
| `test-<word>.yaml` | Optional further tests, one for each case a single run cannot show, such as the loss of a recipe whose `test.yaml` shows the win. The word is lowercase letters and digits. |
| `recipe.json` | The fields below. |

| Field | What to enter |
|---|---|
| `version`, `id` | Format version `1`, and the directory's name. Recipe and note IDs share one namespace. |
| `does` | One sentence: what the code does for a mission. |
| `needs` | What the code must be given to work: files, names, classes in `description.ext`. |
| `silent_failures` | Each mistake that produces no error and a mission that does not work. |
| `check` | How a reader confirms it worked in their own mission. |
| `not_observed` | What the test could not see, such as text on screen. Leave it out if nothing. |
| `look_up` | Commands that print the exact arguments of what the code calls. |
| `proof` | `status` is `proven` or `unproven`. A proven recipe gives `game_version`, `checked_on` and `files_sha256`. An unproven one gives a `reason`. |

Three rules make a passing test mean something:

- Run the recipe from `init.sqf`. The test's `setup` runs unscheduled through `exec`, so it
  cannot stand in for `init.sqf`. Use `setup` only for what the player or the world would do:
  kill a unit, move the player, set a signal.
- Give every "becomes true" assertion a negative control. Delay the cause by mission time and
  assert the earlier state with `false_for_sim_seconds`. Judging ends as soon as every assertion
  is decided, so a condition that was true from the start proves nothing.
- A script error in `init.sqf`, a spawned block or an event handler reaches only the game's
  log, and the test still passes. The verdict counts the errors logged during the run in
  `log.script_errors`, and `scripts/check-recipes` fails the recipe on any.

A recipe starts `unproven`. Run `scripts/check-recipes` in the game
([procedure](testing.md#recipes)). For each recipe whose every test passes with no logged error,
set `proof` by hand to `proven` with the game version from the verdict, the date, and the digest
the script printed. The CLI refuses a proven recipe whose files differ from that digest, so any
later edit to `mission/` or to a test needs another run in the game. Nothing a run produces is committed.

A reviewer reads the code against the game's own function headers (`aarma functions`), checks
each silent failure was seen or is cited, and compares `proof` with the verdict files of the run.

`aarma notes show ID` prints a recipe as text: its proof status first, then the files, the
test, and the rest. It prints a note the same way. `aarma notes probe` rechecks notes only.

`aarma notes search QUERY` matches a note's ID and claim and a recipe's ID, text and files, and
returns a JSON page with recipes first. Pass `--limit` and
`--offset` to continue through matches. Search works offline.

`aarma notes probe` prints one JSON result per note. It labels source-only notes as skipped and
reports when an executable probe cannot run in the current mode or loses its reply. A pass includes
the target build, mode and PID. Exit 0 means every executable probe passed, 1 means a mismatch,
2 means invalid arguments, 3 means an incomplete check, and 4 means execution was indeterminate.
When several outcomes occur in one run, the highest exit code applies. Source-only skips alone
leave the exit code at 0.
