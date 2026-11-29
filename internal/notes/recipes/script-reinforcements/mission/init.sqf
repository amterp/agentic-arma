// The player asks for reinforcements from the radio menu (0-0-1, Alpha).
// A radio trigger needs no position and fires once when the player picks it.
private _radio = createTrigger ["EmptyDetector", [0, 0, 0], false];
_radio setTriggerActivation ["ALPHA", "PRESENT", false];
_radio setTriggerText "Request reinforcements";
_radio setTriggerStatements ["this", "reinforcementsRequested = true", ""];

// Once asked, a squad appears 300 m behind the player, out of sight, and
// runs to where the player was when the request came.
[] spawn {
    waitUntil { sleep 1; missionNamespace getVariable ["reinforcementsRequested", false] };
    reinforcementsMeet = getPosATL player;
    private _start = player getPos [300, (getDir player) + 180];
    // Arguments of BIS_fnc_spawnGroup: where, which side, and the classes.
    reinforcements = [_start, west, ["B_Soldier_TL_F", "B_Soldier_F", "B_Soldier_F", "B_soldier_AR_F"]] call BIS_fnc_spawnGroup;
    private _waypoint = reinforcements addWaypoint [reinforcementsMeet, 10];
    _waypoint setWaypointType "MOVE";
    _waypoint setWaypointSpeed "FULL";
    _waypoint setWaypointBehaviour "AWARE";
    systemChat "Reinforcements are on their way.";
};
