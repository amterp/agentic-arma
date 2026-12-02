#include "..\recording.hpp"

// Returns the ID a recording uses for an object or group, and the first
// time it sees one writes its entity line and adds the handlers that
// follow it. A handler that names an entity calls this first, so a unit
// spawned and killed between two samples still has its line.
params ["_entity"];
if (isNull _entity) exitWith {""};
// hashValue tells objects apart but not groups: the first group of every
// side has the same one. netId is different for every group.
private _id = if (_entity isEqualType grpNull) then {netId _entity} else {hashValue _entity};
private _seen = missionNamespace getVariable ["aarma_rec_seen", createHashMap];
if (_id in _seen) exitWith {_id};
_seen set [_id, true];

private _cut = uiNamespace getVariable "aarma_fnc_recordCut";
private _record = uiNamespace getVariable "aarma_fnc_recordEvent";
private _fields = [[AARMA_REC_FIELD_ID, _id]];
if (_entity isEqualType grpNull) exitWith {
    _fields append [
        [AARMA_REC_FIELD_ENTITY_KIND, AARMA_REC_ENTITY_GROUP],
        [AARMA_REC_FIELD_NAME, [groupId _entity, AARMA_REC_MAX_NAME_CHARS] call _cut],
        [AARMA_REC_FIELD_SIDE, str side _entity]
    ];
    [AARMA_REC_KIND_ENTITY, _fields] call _record;
    _entity addEventHandler ["WaypointComplete", {
        params ["_group", "_index"];
        [AARMA_REC_KIND_WAYPOINT, [
            [AARMA_REC_FIELD_GROUP_ID, [_group] call (uiNamespace getVariable "aarma_fnc_recordEntity")],
            [AARMA_REC_FIELD_WAYPOINT_INDEX, _index toFixed 0]
        ]] call (uiNamespace getVariable "aarma_fnc_recordEvent");
    }];
    _entity addEventHandler ["CombatModeChanged", {
        params ["_group", "_mode"];
        [AARMA_REC_KIND_COMBAT_MODE, [
            [AARMA_REC_FIELD_GROUP_ID, [_group] call (uiNamespace getVariable "aarma_fnc_recordEntity")],
            [AARMA_REC_FIELD_MODE, _mode]
        ]] call (uiNamespace getVariable "aarma_fnc_recordEvent");
    }];
    _id
};

_fields append [
    [AARMA_REC_FIELD_CLASS, typeOf _entity],
    [AARMA_REC_FIELD_VAR_NAME, [vehicleVarName _entity, AARMA_REC_MAX_NAME_CHARS] call _cut]
];
if (_entity isKindOf "EmptyDetector") exitWith {
    _fields append [
        [AARMA_REC_FIELD_ENTITY_KIND, AARMA_REC_ENTITY_TRIGGER],
        [AARMA_REC_FIELD_NAME, [triggerText _entity, AARMA_REC_MAX_NAME_CHARS] call _cut]
    ];
    [AARMA_REC_KIND_ENTITY, _fields] call _record;
    _id
};
if (_entity isKindOf "CAManBase") exitWith {
    _fields append [
        [AARMA_REC_FIELD_ENTITY_KIND, AARMA_REC_ENTITY_UNIT],
        [AARMA_REC_FIELD_NAME, [name _entity, AARMA_REC_MAX_NAME_CHARS] call _cut],
        [AARMA_REC_FIELD_SIDE, str side group _entity],
        [AARMA_REC_FIELD_GROUP_ID, [group _entity] call (uiNamespace getVariable "aarma_fnc_recordEntity")]
    ];
    [AARMA_REC_KIND_ENTITY, _fields] call _record;
    _entity addEventHandler ["Hit", {
        [AARMA_REC_KIND_HIT, _this] call (uiNamespace getVariable "aarma_fnc_recordCombat");
    }];
    _id
};

_fields pushBack [AARMA_REC_FIELD_ENTITY_KIND, AARMA_REC_ENTITY_VEHICLE];
// An empty vehicle reports the civilian side, which says nothing about it.
if (crew _entity isNotEqualTo []) then {
    _fields pushBack [AARMA_REC_FIELD_SIDE, str side _entity];
};
[AARMA_REC_KIND_ENTITY, _fields] call _record;
// The engine's vehicles list also holds crates and dropped-weapon holders,
// which nobody boards.
if (_entity isKindOf "LandVehicle" || {_entity isKindOf "Air"} || {_entity isKindOf "Ship"}) then {
    _entity addEventHandler ["Hit", {
        [AARMA_REC_KIND_HIT, _this] call (uiNamespace getVariable "aarma_fnc_recordCombat");
    }];
    _entity addEventHandler ["GetIn", {
        params ["_vehicle", "_role", "_unit"];
        private _entity = uiNamespace getVariable "aarma_fnc_recordEntity";
        [AARMA_REC_KIND_GET_IN, [
            [AARMA_REC_FIELD_VEHICLE_ID, [_vehicle] call _entity],
            [AARMA_REC_FIELD_UNIT_ID, [_unit] call _entity],
            [AARMA_REC_FIELD_ROLE, _role]
        ]] call (uiNamespace getVariable "aarma_fnc_recordEvent");
    }];
    _entity addEventHandler ["GetOut", {
        params ["_vehicle", "_role", "_unit"];
        private _entity = uiNamespace getVariable "aarma_fnc_recordEntity";
        [AARMA_REC_KIND_GET_OUT, [
            [AARMA_REC_FIELD_VEHICLE_ID, [_vehicle] call _entity],
            [AARMA_REC_FIELD_UNIT_ID, [_unit] call _entity],
            [AARMA_REC_FIELD_ROLE, _role]
        ]] call (uiNamespace getVariable "aarma_fnc_recordEvent");
    }];
    _entity addEventHandler ["Engine", {
        params ["_vehicle", "_on"];
        [AARMA_REC_KIND_ENGINE, [
            [AARMA_REC_FIELD_VEHICLE_ID, [_vehicle] call (uiNamespace getVariable "aarma_fnc_recordEntity")],
            [AARMA_REC_FIELD_ON, str _on]
        ]] call (uiNamespace getVariable "aarma_fnc_recordEvent");
    }];
};
_id
