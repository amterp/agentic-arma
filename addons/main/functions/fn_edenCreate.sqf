#include "..\protocol.hpp"

params ["_ticket", "", "", "_request", "_response"];
if !(_this call (uiNamespace getVariable "aarma_fnc_admit")) exitWith {};

private _waypoint = (_request get AARMA_FIELD_OPERATION) == AARMA_OP_EDEN_ADD_WAYPOINT;
private _kind = _request getOrDefault [AARMA_FIELD_KIND, ""];
if (_waypoint) then {
    _kind = "waypoint";
};
private _groupID = _request getOrDefault [AARMA_FIELD_GROUP_ID, -1];
private _className = _request getOrDefault [AARMA_FIELD_CLASS_NAME, ""];
private _position = _request getOrDefault [AARMA_FIELD_POSITION_ATL_M, []];
private _crewed = _request getOrDefault [AARMA_FIELD_CREWED, false];
private _reject = uiNamespace getVariable "aarma_fnc_reject";
if (isNil "_kind" || {!(_kind in ["object", "trigger", "logic", "marker", "waypoint"])} ||
    {isNil "_crewed"} || {!(_crewed isEqualType true)} || {_crewed && {_kind != "object"}} ||
    {!_waypoint && {_kind == "waypoint"}} ||
    {_waypoint && {!([_groupID] call (uiNamespace getVariable "aarma_fnc_edenID"))}} ||
    {isNil "_className"} || {!(_className isEqualType "")} || {_className == ""} ||
    {isNil "_position"} || {!(_position isEqualType [])} || {count _position != 3} || {!(_position isEqualTypeAll 0)} ||
    {_position findIf {!finite _x} != -1}) exitWith {
    [_ticket, _response, AARMA_INVALID_ARGUMENTS] call _reject;
};
if !([_ticket] call (uiNamespace getVariable "aarma_fnc_claim")) exitWith {};

private _group = grpNull;
if (_waypoint) then {
    _group = get3DENEntity _groupID;
};
if (_waypoint && {!(_group isEqualType grpNull) || {isNull _group}}) exitWith {
    [_ticket, _response, AARMA_UNKNOWN_EDEN_GROUP] call _reject;
};

private _classAvailable = switch (_kind) do {
    case "object": {
        isClass (configFile >> "CfgVehicles" >> _className) &&
        {!(_className isKindOf "Logic")} && {!(_className isKindOf "Animal")} &&
        {!(_className isKindOf "Animal_Base_F")}
    };
    case "logic": {isClass (configFile >> "CfgVehicles" >> _className) && {_className isKindOf "Logic"}};
    case "trigger": {isClass (configFile >> "CfgNonAIVehicles" >> _className)};
    case "marker": {isClass (configFile >> "CfgMarkers" >> _className)};
    case "waypoint": {
        ("true" configClasses (configFile >> "CfgWaypoints")) findIf {isClass (_x >> _className)} >= 0
    };
    default {false};
};
if (!_classAvailable) exitWith {
    [_ticket, _response, AARMA_UNKNOWN_EDEN_CLASS] call _reject;
};

private _counts = uiNamespace getVariable "aarma_fnc_edenCounts";
_response set [AARMA_FIELD_COUNTS_BEFORE, call _counts];
private _created = nil;
collect3DENHistory {
    _created = if (_waypoint) then {
        _group create3DENEntity ["Waypoint", _className, _position]
    } else {
        create3DENEntity [_kind, _className, _position, !_crewed]
    };
};

private _id = -1;
if !(isNil "_created") then {
    _id = get3DENEntityID _created;
};
private _rows = [];
private _crew = [];
if (_id >= 0) then {
    private _entity = get3DENEntity _id;
    if (_entity isNotEqualTo -1) then {
        private _heldKind = [_entity] call (uiNamespace getVariable "aarma_fnc_edenKind");
        if (_heldKind != "") then {
            _rows pushBack ([_entity, _id, _heldKind] call (uiNamespace getVariable "aarma_fnc_edenReadEntity"));
        };
        // A unit is its own crew, so it is left out.
        if (_crewed && {_entity isEqualType objNull}) then {
            {
                _crew pushBack ([_x, get3DENEntityID _x, "object"] call (uiNamespace getVariable "aarma_fnc_edenReadEntity"));
            } forEach ((crew _entity) - [_entity]);
        };
    };
};
_response set [AARMA_FIELD_CREW, _crew];
_response set [AARMA_FIELD_CREATED_ID, _id toFixed 0];
_response set [AARMA_FIELD_ENTITIES, _rows];
_response set [AARMA_FIELD_COUNTS_AFTER, call _counts];
[_ticket, _response] call (uiNamespace getVariable "aarma_fnc_complete");
