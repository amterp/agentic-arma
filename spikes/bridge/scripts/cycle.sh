#!/usr/bin/env bash
# One start-stop cycle: launch into Eden, preview, return to Eden, stop.
#   cycle.sh <close|kill> [extra game arguments...]
# close: ask the window to close, from inside the desktop session
# kill:  taskkill /F
source "$(dirname "$0")/env.sh"
stop_mode="$1"
shift

ask() { "$CLIENT" exec -timeout 5000 - <<< "$1" | cut -c1-160; }

started=$SECONDS
"$SPIKE_ROOT/scripts/launch.sh" task eden "$@" | tail -1

ready=""
for _ in $(seq 1 120); do
    if reply="$("$CLIENT" exec -timeout 1000 - <<< 'is3DEN' 2>/dev/null)" && grep -q '"text":"true"' <<< "$reply"; then
        ready=yes
        break
    fi
    sleep 0.5
done
[ -n "$ready" ] || { echo "the bridge never answered from Eden"; exit 1; }
echo "ready in Eden after $((SECONDS - started)) s"

pid="$("$CLIENT" exec -via ext start | grep -o 'pid=[0-9]*' | cut -d= -f2)"
echo "game pid $pid"

ask 'do3DENAction "MissionPreview"'
sleep 8
ask '[is3DENPreview, time]'
ask 'endMission "END1"'
sleep 5
ask '(findDisplay 50) closeDisplay 1'
sleep 5
ask '[is3DEN, is3DENPreview]'
"$CLIENT" exec -via ext stats | cut -c1-200

stop_started=$(date +%s.%N)
if [ "$stop_mode" = close ]; then
    win_dir="$(wslpath -w "$WIN_DIR")"
    cp "$SPIKE_ROOT/scripts/close-task.ps1" "$WIN_DIR/close-task.ps1"
    printf '%s' "-NoProfile -ExecutionPolicy Bypass -WindowStyle Hidden -File \"$win_dir\\close-task.ps1\" -ProcessId $pid" > "$WIN_DIR/close-args.txt"
    "$POWERSHELL" -NoProfile -ExecutionPolicy Bypass -File "$win_dir\\launch-task.ps1" \
        -Exe "$(wslpath -w "$POWERSHELL")" -ArgumentsFile "$win_dir\\close-args.txt" -TaskName aarma-spike-close
    cat "$WIN_DIR/close-result.txt" || true
else
    "$SYSTEM32/taskkill.exe" /T /F /PID "$pid"
fi

for _ in $(seq 1 120); do
    "$SYSTEM32/tasklist.exe" /NH /FI "PID eq $pid" | grep -q "$pid" || break
    sleep 0.25
done
if "$SYSTEM32/tasklist.exe" /NH /FI "PID eq $pid" | grep -q "$pid"; then
    echo "still running 30 s after $stop_mode; killing"
    "$SYSTEM32/taskkill.exe" /T /F /PID "$pid"
else
    echo "exited $(echo "$(date +%s.%N) - $stop_started" | bc) s after $stop_mode"
fi

rpt="$(ls -t "$WIN_DIR"/profile/*.rpt | head -1)"
echo "log $(basename "$rpt"), last lines that are not the spike's:"
grep -av 'aarma-spike\]' "$rpt" | tail -4 | cut -c1-200
