#!/usr/bin/env bash
# Copies the build to a directory Windows can load it from, outside the
# game's install directory and outside the player's profile.
source "$(dirname "$0")/env.sh"

mod_dir="$WIN_DIR/@aarma_spike"
mkdir -p "$mod_dir/addons" "$WIN_DIR/profile" "$WIN_DIR/mission/spike.VR"

cp "$BUILD_DIR/aarma_spike_x64.dll" "$mod_dir/aarma_spike_x64.dll"
cp "$SPIKE_ROOT/mod/.hemttout/build/addons/aarma_spike_main.pbo" "$mod_dir/addons/aarma_spike_main.pbo"
cp "$BUILD_DIR/spike-client.exe" "$BUILD_DIR/pipeprobe.exe" "$WIN_DIR/"
cp "$SPIKE_ROOT/mission/spike.VR/mission.sqm" "$WIN_DIR/mission/spike.VR/mission.sqm"
cp "$SPIKE_ROOT/scripts/launch-task.ps1" "$SPIKE_ROOT/scripts/focus-task.ps1" "$WIN_DIR/"

echo "deployed to $WIN_DIR"
