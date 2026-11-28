#!/usr/bin/env bash
# Starts the game with only the spike's mod and a throwaway profile.
#   launch.sh <task|direct|steam> <eden|menu> [extra game arguments...]
# task:   through a one-shot interactive scheduled task
# direct: as a child of this shell
# steam:  by asking the running Steam client
source "$(dirname "$0")/env.sh"

route="$1"
state="$2"
shift 2

if "$SYSTEM32/tasklist.exe" /FI "IMAGENAME eq arma3_x64.exe" /NH | grep -qi arma3_x64; then
    echo "a game is already running; not starting another" >&2
    exit 1
fi

win_dir="$(wslpath -w "$WIN_DIR")"
arguments="-mod=\"$win_dir\\@aarma_spike\" -profiles=\"$win_dir\\profile\" -name=spike -window -skipIntro -noSplash"
case "$state" in
    eden) arguments="$arguments \"$win_dir\\mission\\spike.VR\\mission.sqm\"" ;;
    menu) arguments="$arguments -world=empty" ;;
    *) echo "state must be eden or menu" >&2; exit 1 ;;
esac
if [ "$#" -gt 0 ]; then
    arguments="$arguments $*"
fi
echo "arguments: $arguments"

case "$route" in
    task)
        printf '%s' "$arguments" > "$WIN_DIR/launch-args.txt"
        "$POWERSHELL" -NoProfile -ExecutionPolicy Bypass -File "$win_dir\\launch-task.ps1" \
            -Exe "$(wslpath -w "$ARMA_DIR/arma3_x64.exe")" -ArgumentsFile "$win_dir\\launch-args.txt"
        ;;
    direct)
        # Stays in the foreground: the game is a child of this shell.
        cd "$ARMA_DIR"
        eval "./arma3_x64.exe $arguments"
        ;;
    steam)
        # Run in the desktop session too, so the command reaches the Steam
        # client that is already running there.
        : "${STEAM_EXE:?set STEAM_EXE to steam.exe, as a WSL path}"
        printf '%s' "-applaunch 107410 -noLauncher $arguments" > "$WIN_DIR/launch-args.txt"
        "$POWERSHELL" -NoProfile -ExecutionPolicy Bypass -File "$win_dir\\launch-task.ps1" \
            -Exe "$(wslpath -w "$STEAM_EXE")" -ArgumentsFile "$win_dir\\launch-args.txt"
        ;;
    *) echo "route must be task, direct or steam" >&2; exit 1 ;;
esac
