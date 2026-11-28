# Bridge spike

Throwaway code that answered build-order step 0 in [the design](../../docs/design.md): does a Go
library, built as a Windows DLL, work as an Arma 3 extension, and does a request make the round
trip from a client, over a named pipe, into SQF and back. It does. What the spike observed about
the engine is recorded in the design document; this directory keeps the code those observations
came from, because the real extension starts from the same entry points, pipe flags and build
command.

Nothing here is production code. It has no tests, the client sends raw SQF text, and the addon
runs whatever it is sent. It is its own Go module so that the project's module and gate ignore it.

## What is here

| Path | What it is |
|---|---|
| `extension/` | The extension. `exports.go` has the four entry points the engine looks up, `callback.go` calls the engine's callback from a goroutine, `commands.go` has the test commands and the pipe loop |
| `pipe/` | Creates the named pipe: one instance, byte mode, `PIPE_REJECT_REMOTE_CLIENTS`, and a protected DACL that allows only the process's own user |
| `client/` | `spike-client.exe`: sends a request, prints the reply, prints the pipe's security descriptor |
| `pipeprobe/` | A pipe with the same descriptor and no reject flag: the control that shows the flag is what refuses a remote path |
| `mod/` | A HEMTT project with one addon. It registers an `ExtensionCallback` handler, a polling `EachFrame` handler and a `ScriptError` handler at every point the game offers: game start, mission start, each editor event, and the main menu and debriefing displays. Each request is bracketed by two log lines, and its reply says how many `ScriptError` events arrived while it ran |
| `mission/` | A one-unit mission, so the game can be started straight into the editor |
| `scripts/` | Build, deploy, launch, one start-stop cycle, and `focus.sh`, which covers, minimizes or restores the game's window |

## Running it

It needs Windows with Arma 3 and Steam running in a logged-on desktop session, and WSL with Go,
`x86_64-w64-mingw32-gcc` and HEMTT. BattlEye must be off: start `arma3_x64.exe`, not the launcher.

```sh
export ARMA_DIR="<the Arma 3 install directory, as a WSL path>"
scripts/build.sh               # DLL, client, control server, PBO
scripts/deploy.sh              # copies them to %LOCALAPPDATA%\aarma-spike
scripts/launch.sh task eden    # starts the game into the editor
scripts/cycle.sh close         # or: one full start, preview, return, stop cycle
```

`deploy.sh` prints the directory it copied to. The game runs with only this mod and a throwaway
profile inside that directory, so no installed mod loads and the player's own profile is not
touched. With the game in the editor, from that directory:

```sh
./spike-client.exe exec - <<< 'diag_frameNo'              # through the engine callback
./spike-client.exe exec -via poll - <<< 'is3DEN'          # through per-frame polling
./spike-client.exe exec -via ext stats                    # answered by the extension, no SQF
./spike-client.exe sd                                     # the pipe's owner and DACL
```

A second spike used the same code to find out what the `ScriptError` event reports and whether
the bridge keeps answering when the game's window is covered or minimized:

```sh
./spike-client.exe exec - <<< '[] select 5'               # the reply's last field counts its errors
scripts/focus.sh minimize <game pid>                      # also: cover, restore, report
```

`launch.sh` has three routes. `task` registers a one-shot interactive scheduled task, runs it and
removes it; it is the route that works from a login with no desktop, such as ssh. `direct` starts
the game as a child of the calling shell. `steam` asks the running Steam client.

Do not use `direct` from a login that has no desktop. The game starts in the services session,
fails to create its display, and Steam restarts itself into that session too, leaving the desktop
without a Steam client until it is shut down and started again.
