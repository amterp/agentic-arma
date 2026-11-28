#!/usr/bin/env bash
# Shows the running game processes with their session, or stops one by pid.
#   game.sh list
#   game.sh stop <pid>
source "$(dirname "$0")/env.sh"

case "$1" in
    list)
        "$SYSTEM32/tasklist.exe" /V /FO CSV /NH /FI "IMAGENAME eq arma3_x64.exe" | cut -d, -f1-4,9 || true
        "$SYSTEM32/tasklist.exe" /FO CSV /NH /FI "IMAGENAME eq arma3launcher.exe" | cut -d, -f1-4 || true
        ;;
    stop)
        "$SYSTEM32/taskkill.exe" /T /F /PID "$2"
        ;;
    *) echo "usage: game.sh list | stop <pid>" >&2; exit 1 ;;
esac
