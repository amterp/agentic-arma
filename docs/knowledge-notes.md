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

`aarma notes search QUERY` matches IDs and claim text and returns a JSON page. Pass `--limit` and
`--offset` to continue through matches. Search works offline.

`aarma notes probe` prints one JSON result per note. It labels source-only notes as skipped and
reports when an executable probe cannot run in the current mode or loses its reply. A pass includes
the target build, mode and PID. Exit 0 means every executable probe passed, 1 means a mismatch,
2 means invalid arguments, 3 means an incomplete check, and 4 means execution was indeterminate.
When several outcomes occur in one run, the highest exit code applies. Source-only skips alone
leave the exit code at 0.
