#include "..\protocol.hpp"

params ["_ticket", "", "", "_request", "_response"];
if !(_this call (uiNamespace getVariable "aarma_fnc_admit")) exitWith {};

private _id = _request getOrDefault [AARMA_FIELD_ENTITY_ID, -1];
if !([_id] call (uiNamespace getVariable "aarma_fnc_edenID")) exitWith {
    [_ticket, _response, AARMA_INVALID_ARGUMENTS] call (uiNamespace getVariable "aarma_fnc_reject");
};
if !([_ticket] call (uiNamespace getVariable "aarma_fnc_claim")) exitWith {};

private _entity = get3DENEntity _id;
private _found = _entity isNotEqualTo -1;
private _kinds = AARMA_EDEN_KINDS;
private _kind = "";
if (_found) then {
    private _entities = all3DENEntities;
    private _index = _entities findIf {_x isEqualType [] && {_entity in _x}};
    if (_index >= 0) then {
        _kind = _kinds select _index;
    };
};
if (_found && {_kind == ""}) exitWith {
    [_ticket, _response, AARMA_INVALID_ARGUMENTS] call (uiNamespace getVariable "aarma_fnc_reject");
};

private _counts = uiNamespace getVariable "aarma_fnc_edenCounts";
_response set [AARMA_FIELD_COUNTS_BEFORE, call _counts];
private _groups = [];
if (_found) then {
    private _groupID = switch (_kind) do {
        case "group": {_id};
        case "object": {get3DENEntityID (group _entity)};
        case "waypoint": {get3DENEntityID (_entity select 0)};
        default {-1};
    };
    if (_groupID >= 0) then {
        _groups pushBack _groupID;
    };
    collect3DENHistory {
        delete3DENEntities [_entity];
    };
};
_response set [AARMA_FIELD_FOUND_BEFORE, _found];
_response set [AARMA_FIELD_FOUND_AFTER, get3DENEntity _id isNotEqualTo -1];
_response set [AARMA_FIELD_KIND, _kind];
_response set [AARMA_FIELD_SOURCE_GROUPS, _groups call (uiNamespace getVariable "aarma_fnc_edenGroupRefs")];
_response set [AARMA_FIELD_COUNTS_AFTER, call _counts];
[_ticket, _response] call (uiNamespace getVariable "aarma_fnc_complete");
