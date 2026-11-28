#!/usr/bin/env bash
# Runs focus-task.ps1 in the desktop session and prints what it reported.
#   focus.sh <report|minimize|restore|cover> <pid> [seconds the cover stays up]
source "$(dirname "$0")/env.sh"

action="$1"
pid="$2"
seconds="${3:-20}"

win_dir="$(wslpath -w "$WIN_DIR")"
printf '%s' "-NoProfile -ExecutionPolicy Bypass -WindowStyle Hidden -File \"$win_dir\\focus-task.ps1\" -ProcessId $pid -Action $action -Seconds $seconds" > "$WIN_DIR/focus-args.txt"
"$POWERSHELL" -NoProfile -ExecutionPolicy Bypass -File "$win_dir\\launch-task.ps1" \
    -Exe "$(wslpath -w "$POWERSHELL")" -ArgumentsFile "$win_dir\\focus-args.txt" -TaskName aarma-spike-focus > /dev/null
cat "$WIN_DIR/focus-result.txt"
