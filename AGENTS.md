# Working in this repository

agentic-arma lets AI coding agents build single-player Arma 3 scenarios and verify them. Read
[docs/design.md](docs/design.md) before changing anything; it explains the parts and the rules
they follow.

## This repository is public

Write everything as if a stranger will read it: code, docs, commit messages, kan cards and Fencil
records. Leave out names of people, machine names, local paths, account details and anything
about private projects. Never commit Bohemia Interactive wiki content or data derived from it.

## Decisions

This project records its decisions with Fencil. Before changing what the system does or is built with, run `fencil search` for the decisions that cover it.

## Work tracking

Work is tracked on a kan board in `.kan/`. `kan board describe` explains the columns and fields.
Take work with `kan ready`. Cards you create are `provenance=ai-proposed` unless the owner asked
for the work.

## Testing

Read [docs/testing.md](docs/testing.md) before writing code or tests. Two rules matter most: keep
SQF thin and put logic in Go, and when the game behaves differently from the fake game, add a
conformance case before changing code.

## Security rules that are easy to break

The bridge runs a native library inside a game process and executes script an agent sends. These
rules are recorded as decisions and summarized in the design document's "Trust" section:

- No TCP or HTTP listener, anywhere.
- The extension moves bytes over one pipe and appends lines to playthrough recordings in its own
  directory, and can do nothing else: no process launch, no URL open, no network, and no file
  access beyond creating and appending to those recordings. It takes no path or file name, and
  never reads, renames or deletes a file.
- Nothing updates itself. Nothing is fetched except by a command the user runs for that purpose,
  and the only code fetched is the speech engine `aarma voice fetch` installs, pinned by version
  and SHA-256 in the CLI build.
- The CLI runs a text-to-speech program only when the user named it in their own `voice.json`.
  Nothing in a mission, a dialogue file or a staging directory can name a program to run.
- No multiplayer code paths.

A change that touches any of these carries the `security` label on its card.

## Third-party code

This project is licensed under Apache 2.0. Code from another project may be borrowed only when
its license is compatible (MIT is), and someone has read what is being copied. Keep the original
copyright and license notice with the copy and record where it came from.
