#include "..\protocol.hpp"

params ["_ticket", "", "", "_request", "_response"];
if !(_this call (uiNamespace getVariable "aarma_fnc_admit")) exitWith {};

private _id = _request getOrDefault [AARMA_FIELD_ENTITY_ID, -1];
private _attribute = _request getOrDefault [AARMA_FIELD_ATTRIBUTE, ""];
if (isNil "_id" || {!(_id isEqualType 0)} || {isNil "_attribute"} || {!(_attribute isEqualType "")} || {_attribute == ""} ||
    {!(AARMA_FIELD_VALUE in _request)} || {isNil {_request get AARMA_FIELD_VALUE}}) exitWith {
    [_ticket, _response, AARMA_INVALID_ARGUMENTS] call (uiNamespace getVariable "aarma_fnc_reject");
};
if !([_ticket] call (uiNamespace getVariable "aarma_fnc_claim")) exitWith {};

private _value = _request get AARMA_FIELD_VALUE;
private _entity = get3DENEntity _id;
private _found = _entity isNotEqualTo -1;
private _accepted = false;
private _held = [];
if (_found) then {
    // One history step, so the write is one undo in the editor.
    collect3DENHistory {
        _accepted = _entity set3DENAttribute [_attribute, _value];
    };
    // A marker's entity is its name, so after a markerName write only its
    // ID still finds it.
    _held = (get3DENEntity _id) get3DENAttribute _attribute;
};
_response set [AARMA_FIELD_FOUND, _found];
_response set [AARMA_FIELD_ACCEPTED, _accepted];
_response set [AARMA_FIELD_RECEIVED, [_value] call (uiNamespace getVariable "aarma_fnc_value")];
_response set [AARMA_FIELD_HELD, _held call (uiNamespace getVariable "aarma_fnc_value")];
[_ticket, _response] call (uiNamespace getVariable "aarma_fnc_complete");
