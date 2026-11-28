# Sourced by the other scripts. Everything machine-specific comes from the
# environment or is asked of Windows, so no local path is written here.
set -euo pipefail

: "${ARMA_DIR:?set ARMA_DIR to the Arma 3 install directory, as a WSL path}"

SYSTEM32=/mnt/c/Windows/System32
POWERSHELL="$SYSTEM32/WindowsPowerShell/v1.0/powershell.exe"

SPIKE_ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
BUILD_DIR="$SPIKE_ROOT/build"

local_app_data="$("$SYSTEM32/cmd.exe" /d /c 'echo %LOCALAPPDATA%' 2>/dev/null | tr -d '\r')"
WIN_DIR="$(wslpath -u "$local_app_data")/aarma-spike"
CLIENT="$WIN_DIR/spike-client.exe"
