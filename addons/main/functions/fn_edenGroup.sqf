#include "..\protocol.hpp"

params ["_ticket", "", "", "_request", "_response"];
if !(_this call (uiNamespace getVariable "aarma_fnc_admit")) exitWith {};

private _groupID = _request getOrDefault [AARMA_FIELD_GROUP_ID, -1];
private _ids = _request getOrDefault [AARMA_FIELD_UNIT_IDS, []];
private _validID = uiNamespace getVariable "aarma_fnc_edenID";
private _reject = uiNamespace getVariable "aarma_fnc_reject";
if (!([_groupID] call _validID) || {isNil "_ids"} || {!(_ids isEqualType [])} ||
    {count _ids == 0} || {count _ids > AARMA_MAX_EDEN_GROUP_UNITS} ||
    {_ids findIf {!([_x] call _validID)} >= 0} || {count (_ids arrayIntersect _ids) != count _ids}) exitWith {
    [_ticket, _response, AARMA_INVALID_ARGUMENTS] call _reject;
};
if !([_ticket] call (uiNamespace getVariable "aarma_fnc_claim")) exitWith {};

private _group = get3DENEntity _groupID;
if !(_group isEqualType grpNull && {!isNull _group}) exitWith {
    [_ticket, _response, AARMA_UNKNOWN_EDEN_GROUP] call _reject;
};
private _units = _ids apply {get3DENEntity _x};
if (_units findIf {!(_x isEqualType objNull) || {isNull _x} || {!(_x isKindOf "Man")}} >= 0) exitWith {
    [_ticket, _response, AARMA_UNKNOWN_EDEN_UNIT] call _reject;
};

private _sources = [];
{
    private _id = get3DENEntityID (group _x);
    if (_id >= 0 && {_id != _groupID}) then {
        _sources pushBackUnique _id;
    };
} forEach _units;

private _counts = uiNamespace getVariable "aarma_fnc_edenCounts";
_response set [AARMA_FIELD_COUNTS_BEFORE, call _counts];
collect3DENHistory {
    add3DENConnection ["Group", _units, _group];
};
private _held = _ids apply {
    private _unit = get3DENEntity _x;
    private _parentID = -1;
    private _found = _unit isEqualType objNull && {!isNull _unit};
    if (_found) then {
        _parentID = get3DENEntityID (group _unit);
    };
    createHashMapFromArray [
        [AARMA_FIELD_ENTITY_ID, _x toFixed 0],
        [AARMA_FIELD_GROUP_ID, _parentID toFixed 0],
        [AARMA_FIELD_FOUND, _found]
    ]
};
_response set [AARMA_FIELD_UNITS, _held];
_response set [AARMA_FIELD_SOURCE_GROUPS, _sources call (uiNamespace getVariable "aarma_fnc_edenGroupRefs")];
_response set [AARMA_FIELD_COUNTS_AFTER, call _counts];
[_ticket, _response] call (uiNamespace getVariable "aarma_fnc_complete");
