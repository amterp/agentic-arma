// Puts each unit of a group at one of a building's positions and keeps it
// there. Arguments: the group, the building. Returns how many units it
// placed; units beyond the building's positions are left where they are.
params ["_group", "_building"];

// BIS_fnc_buildingPositions lists the positions the building's model
// defines, as positions above the ground.
private _positions = [_building] call BIS_fnc_buildingPositions;
private _placed = 0;
{
    if (_forEachIndex >= count _positions) then { break };
    // A follower that has already planned its way to its formation place
    // is put back on that path a moment after setPosATL, and disableAI
    // "PATH" does not drop a path already planned. doStop does.
    doStop _x;
    _x setPosATL (_positions select _forEachIndex);
    // Without this the unit walks back to its group's formation.
    _x disableAI "PATH";
    _x setUnitPos "UP";
    _placed = _placed + 1;
} forEach units _group;
_placed
