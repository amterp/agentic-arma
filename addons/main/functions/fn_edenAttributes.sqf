#include "..\protocol.hpp"

params ["_ticket", "", "", "_request", "_response"];
if !(_this call (uiNamespace getVariable "aarma_fnc_admit")) exitWith {};

private _id = _request getOrDefault [AARMA_FIELD_ENTITY_ID, -1];
private _names = _request getOrDefault [AARMA_FIELD_ATTRIBUTES, []];
if (!([_id] call (uiNamespace getVariable "aarma_fnc_edenID")) || {isNil "_names"} || {!(_names isEqualType [])} ||
    {count _names == 0} || {count _names > AARMA_MAX_EDEN_ATTRIBUTES} ||
    {_names findIf {isNil "_x" || {!(_x isEqualType "")} || {_x == ""} || {count _x > AARMA_MAX_EDEN_ATTRIBUTE_NAME}} >= 0}) exitWith {
    [_ticket, _response, AARMA_INVALID_ARGUMENTS] call (uiNamespace getVariable "aarma_fnc_reject");
};
if !([_ticket] call (uiNamespace getVariable "aarma_fnc_claim")) exitWith {};

private _entity = get3DENEntity _id;
private _found = _entity isNotEqualTo -1;
private _kind = "";
private _className = "";
private _held = [];
if (_found) then {
    _kind = [_entity] call (uiNamespace getVariable "aarma_fnc_edenKind");
    if (_kind in ["object", "trigger", "logic"]) then {
        _className = typeOf _entity;
    };
    _held = _names apply {
        createHashMapFromArray [
            [AARMA_FIELD_ATTRIBUTE, _x],
            [AARMA_FIELD_HELD, (_entity get3DENAttribute _x) call (uiNamespace getVariable "aarma_fnc_value")]
        ]
    };
};
_response set [AARMA_FIELD_FOUND, _found];
_response set [AARMA_FIELD_KIND, _kind];
_response set [AARMA_FIELD_CLASS_NAME, _className];
_response set [AARMA_FIELD_HELD_ATTRIBUTES, _held];
[_ticket, _response] call (uiNamespace getVariable "aarma_fnc_complete");
