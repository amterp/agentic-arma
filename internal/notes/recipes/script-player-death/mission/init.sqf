// Runs when this unit dies. The ending goes through spawn because event
// handler code may not wait.
player addEventHandler ["Killed", {
    playerDied = true;
    [] spawn {
        ["PlayerKilled", false] call BIS_fnc_endMission;
        deathEndingRequested = true;
    };
}];
