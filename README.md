# agentic-arma

Tools that let an AI coding agent build single-player Arma 3 scenarios and check that they work.

Status: design stage. Nothing here runs yet. [docs/design.md](docs/design.md) describes what is
planned and why.

The project has three parts:

- **A live bridge** into the running game and its Eden editor, so an agent can place units, run
  script, read the game's log, take screenshots and run scripted tests of a scenario.
- **Offline checks** that find defects in a mission folder in seconds, without starting the game.
- **A knowledge base**: a locally built index of the Bohemia Interactive wiki, data dumped from
  the game (the classes in your modset, terrain), and reviewed notes.

It covers the Eden editor and single-player missions on Windows. Multiplayer is out of scope.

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
