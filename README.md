# agentic-arma

Tools that let an AI coding agent build single-player Arma 3 scenarios and check that they work.

The CLI can look up SQF commands and event handlers and check mission scripts. The live bridge is
in development.
[docs/design.md](docs/design.md) describes how the parts fit together.

The project has three parts:

- **A live bridge** into the running game and its Eden editor, so an agent can place units, run
  script, read the game's log, take screenshots and run scripted tests of a scenario.
- **Offline checks** that find defects in a mission folder in seconds, without starting the game.
- **A knowledge base**: a locally built index of the Bohemia Interactive wiki, data dumped from
  the game (the classes in your modset, terrain), and reviewed notes.

It covers the Eden editor and single-player missions on Windows. Multiplayer is out of scope.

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
examined. `check` reports an incomplete result if parsing fails, a tool fails, or preprocessing
could change an embedded script. Exit codes are 0 for a clean run, 1 for findings, 2 for invalid
arguments, and 3 for an incomplete check.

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
