#include "..\recording.hpp"

// Takes one group of samples: "player" each second, "fast" for what moves
// or flips quickly, "slow" for every unit and group. It reads engine values
// and formats them; it decides nothing about what they mean.
params ["_which"];
private _entity = uiNamespace getVariable "aarma_fnc_recordEntity";
private _record = uiNamespace getVariable "aarma_fnc_recordEvent";
private _rows = uiNamespace getVariable "aarma_fnc_recordRows";
private _cut = uiNamespace getVariable "aarma_fnc_recordCut";

if (_which == "player") exitWith {
    private _player = player;
    if (isNull _player) exitWith {};
    if (_player isNotEqualTo (missionNamespace getVariable ["aarma_rec_player", objNull])) then {
        missionNamespace setVariable ["aarma_rec_player", _player];
        [AARMA_REC_KIND_PLAYER_CHANGED, [[AARMA_REC_FIELD_PLAYER_ID, [_player] call _entity]]] call _record;
    };
    if !(_player getVariable ["aarma_rec_hooked", false]) then {
        _player setVariable ["aarma_rec_hooked", true];
        _player addEventHandler ["TaskSetAsCurrent", {
            params ["", "_task"];
            [AARMA_REC_KIND_TASK_CURRENT, [[AARMA_REC_FIELD_TASK_ID, str _task]]] call (uiNamespace getVariable "aarma_fnc_recordEvent");
        }];
    };
    private _vehicle = vehicle _player;
    [AARMA_REC_KIND_PLAYER, [
        [AARMA_REC_FIELD_POS_ASL, (getPosASL _player) apply {_x toFixed 1}],
        [AARMA_REC_FIELD_DIR, (getDir _player) toFixed 0],
        [AARMA_REC_FIELD_VEHICLE_ID, ["", [_vehicle] call _entity] select (_vehicle isNotEqualTo _player)],
        [AARMA_REC_FIELD_DAMAGE, (damage _player) toFixed 2],
        [AARMA_REC_FIELD_ACC_TIME, accTime toFixed 2],
        [AARMA_REC_FIELD_FPS, diag_fps toFixed 0]
    ]] call _record;

    // Empty until the mission ends or the player dies. Written on every
    // change, since a failure can follow the player's death.
    private _end = missionEnd;
    private _endText = str _end;
    private _last = missionNamespace getVariable "aarma_rec_last";
    if ((_end param [0, ""]) != "" && {(_last getOrDefault [AARMA_REC_KIND_MISSION_END, ""]) isNotEqualTo _endText}) then {
        _last set [AARMA_REC_KIND_MISSION_END, _endText];
        [AARMA_REC_KIND_MISSION_END, [
            [AARMA_REC_FIELD_ENDING, [_end param [0, ""], AARMA_REC_MAX_NAME_CHARS] call _cut],
            [AARMA_REC_FIELD_FAILED, str (_end param [1, false])]
        ]] call _record;
    };
};

if (_which == "fast") exitWith {
    private _vehicles = vehicles select {_x isKindOf "LandVehicle" || {_x isKindOf "Air"} || {_x isKindOf "Ship"}};
    [AARMA_REC_KIND_VEHICLES, (_vehicles select [0, AARMA_REC_MAX_VEHICLES]) apply {
        (getPosASL _x) params ["_east", "_north", "_up"];
        [[_x] call _entity, _east toFixed 1, _north toFixed 1, _up toFixed 1, ((getPosATL _x) select 2) toFixed 1,
            str isTouchingGround _x, str isEngineOn _x, (speed _x) toFixed 0, (count crew _x) toFixed 0, (damage _x) toFixed 2]
    }, false, count _vehicles > AARMA_REC_MAX_VEHICLES] call _rows;

    private _tasks = simpleTasks player;
    [AARMA_REC_KIND_TASKS, (_tasks select [0, AARMA_REC_MAX_TASKS]) apply {
        private _destination = taskDestination _x;
        // A task can be attached to an object, which the JSON encoder
        // would write as null.
        private _where = if (_destination isEqualType objNull) then {
            [_destination] call _entity
        } else {
            (_destination apply {_x toFixed 1}) joinString ","
        };
        [[str _x, AARMA_REC_MAX_NAME_CHARS] call _cut, [(taskDescription _x) select 1, AARMA_REC_MAX_NAME_CHARS] call _cut,
            taskState _x, _where]
    }, true, count _tasks > AARMA_REC_MAX_TASKS] call _rows;

    private _triggers = allMissionObjects "EmptyDetector";
    [AARMA_REC_KIND_TRIGGERS, (_triggers select [0, AARMA_REC_MAX_TRIGGERS]) apply {
        [[_x] call _entity, str triggerActivated _x]
    }, true, count _triggers > AARMA_REC_MAX_TRIGGERS] call _rows;
};

private _units = allUnits + allDeadMen;
[AARMA_REC_KIND_UNITS, (_units select [0, AARMA_REC_MAX_UNITS]) apply {
    (getPosASL _x) params ["_east", "_north", "_up"];
    private _vehicle = vehicle _x;
    [[_x] call _entity, _east toFixed 1, _north toFixed 1, _up toFixed 1, (getDir _x) toFixed 0,
        ["", [_vehicle] call _entity] select (_vehicle isNotEqualTo _x), str alive _x, (damage _x) toFixed 2]
}, false, count _units > AARMA_REC_MAX_UNITS] call _rows;

private _groups = allGroups;
[AARMA_REC_KIND_GROUPS, (_groups select [0, AARMA_REC_MAX_GROUPS]) apply {
    [[_x] call _entity, [leader _x] call _entity, behaviour leader _x, combatMode _x,
        (currentWaypoint _x) toFixed 0, (count units _x) toFixed 0]
}, true, count _groups > AARMA_REC_MAX_GROUPS] call _rows;
