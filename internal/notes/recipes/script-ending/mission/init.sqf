// Wait for the mission to decide its outcome, then end. Arguments: the
// CfgDebriefing class from description.ext, then true for a win or false
// for a loss.
[] spawn {
    waitUntil { sleep 1; missionNamespace getVariable ["convoyOutcome", ""] != "" };
    if (convoyOutcome == "saved") then {
        ["ConvoySaved", true] call BIS_fnc_endMission;
    } else {
        ["ConvoyLost", false] call BIS_fnc_endMission;
    };
    endingRequested = true;
};
