#include "..\protocol.hpp"

params ["_ticket", "", "", "_request", "_response"];
if !(_this call (uiNamespace getVariable "aarma_fnc_admit")) exitWith {};

private _groupID = _request getOrDefault [AARMA_FIELD_GROUP_ID, -1];
private _after = _request getOrDefault [AARMA_FIELD_AFTER_ID, -2];
private _limit = _request getOrDefault [AARMA_FIELD_LIMIT, -1];
private _validID = uiNamespace getVariable "aarma_fnc_edenID";
private _reject = uiNamespace getVariable "aarma_fnc_reject";
if (!([_groupID] call _validID) ||
    {isNil "_after"} || {_after isNotEqualTo -1 && {!([_after] call _validID)}} ||
    {isNil "_limit"} || {!(_limit isEqualType 0)} || {_limit < 1} || {_limit > AARMA_MAX_EDEN_PAGE} || {_limit != floor _limit}) exitWith {
    [_ticket, _response, AARMA_INVALID_ARGUMENTS] call _reject;
};
if !([_ticket] call (uiNamespace getVariable "aarma_fnc_claim")) exitWith {};

private _group = get3DENEntity _groupID;
if !(_group isEqualType grpNull && {!isNull _group}) exitWith {
    [_ticket, _response, AARMA_UNKNOWN_EDEN_GROUP] call _reject;
};

private _afterIndex = -1;
if (_after isNotEqualTo -1) then {
    private _waypoint = get3DENEntity _after;
    if (_waypoint isEqualType [] && {count _waypoint == 2} && {(_waypoint select 0) isEqualTo _group}) then {
        _afterIndex = _waypoint select 1;
    };
};
if (_after isNotEqualTo -1 && {_afterIndex < 0}) exitWith {
    [_ticket, _response, AARMA_UNKNOWN_WAYPOINT] call _reject;
};

private _byIndex = createHashMap;
{
    _x params ["_owner", "_index"];
    if (_owner isEqualTo _group && {_index > _afterIndex}) then {
        _byIndex set [_index, _x];
    };
} forEach (all3DENEntities select 4);
private _indices = keys _byIndex;
_indices sort true;
private _read = uiNamespace getVariable "aarma_fnc_edenReadEntity";
private _rows = (_indices select [0, _limit]) apply {
    private _entity = _byIndex get _x;
    [_entity, get3DENEntityID _entity, "waypoint"] call _read
};
_response set [AARMA_FIELD_ENTITIES, _rows];
_response set [AARMA_FIELD_MORE, count _indices > _limit];
[_ticket, _response] call (uiNamespace getVariable "aarma_fnc_complete");
