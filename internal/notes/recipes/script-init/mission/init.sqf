// The game runs init.sqf once when the mission starts. It runs scheduled,
// so it may wait with sleep and waitUntil. Start each part of the mission
// from here.
missionInitStarted = true;

// A wait holds up every line after it. Work that waits goes in its own
// spawned block, and the lines below run at once.
[] spawn {
    sleep 2;
    missionOpeningDone = true;
};

// Code in an event handler, in a trigger's statements or sent through
// `aarma exec` runs unscheduled: sleep and waitUntil are errors there.
// From such code, hand anything that waits to spawn, as above.
missionInitFinished = true;
