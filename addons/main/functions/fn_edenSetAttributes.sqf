#include "..\protocol.hpp"

params ["_ticket", "", "", "_request", "_response"];
if !(_this call (uiNamespace getVariable "aarma_fnc_admit")) exitWith {};

private _id = _request getOrDefault [AARMA_FIELD_ENTITY_ID, -1];
private _wantKind = _request getOrDefault [AARMA_FIELD_KIND, ""];
private _names = _request getOrDefault [AARMA_FIELD_ATTRIBUTES, []];
private _values = _request getOrDefault [AARMA_FIELD_VALUES, []];
private _kinds = AARMA_EDEN_KINDS;
private _reject = uiNamespace getVariable "aarma_fnc_reject";
if (!([_id] call (uiNamespace getVariable "aarma_fnc_edenID")) || {isNil "_wantKind"} || {!(_wantKind isEqualType "")} ||
    {_kinds findIf {_x isEqualTo _wantKind} < 0} || {isNil "_names"} || {!(_names isEqualType [])} || {isNil "_values"} || {!(_values isEqualType [])} ||
    {count _names == 0} || {count _names > AARMA_MAX_EDEN_ATTRIBUTES} || {count _values != count _names} ||
    {_names findIf {isNil "_x" || {!(_x isEqualType "")} || {_x == ""} || {count _x > AARMA_MAX_EDEN_ATTRIBUTE_NAME}} >= 0} ||
    {_values findIf {isNil "_x"} >= 0}) exitWith {
    [_ticket, _response, AARMA_INVALID_ARGUMENTS] call _reject;
};
if !([_ticket] call (uiNamespace getVariable "aarma_fnc_claim")) exitWith {};

private _entity = get3DENEntity _id;
private _found = _entity isNotEqualTo -1;
private _kind = "";
if (_found) then {
    _kind = [_entity] call (uiNamespace getVariable "aarma_fnc_edenKind");
};
if (_found && {_wantKind != ""} && {_kind != _wantKind}) exitWith {
    [_ticket, _response, AARMA_WRONG_EDEN_KIND] call _reject;
};

private _writes = [];
if (_found) then {
    private _accepted = [];
    // One history step, so the whole request is one undo in the editor.
    // A marker's entity is its name, so a markerName write leaves _entity
    // naming no marker: look it up by ID again after every write.
    collect3DENHistory {
        {
            _accepted pushBack (_entity set3DENAttribute [_x, _values select _forEachIndex]);
            _entity = get3DENEntity _id;
        } forEach _names;
    };
    private _value = uiNamespace getVariable "aarma_fnc_value";
    {
        _writes pushBack createHashMapFromArray [
            [AARMA_FIELD_ATTRIBUTE, _x],
            [AARMA_FIELD_ACCEPTED, _accepted select _forEachIndex],
            [AARMA_FIELD_RECEIVED, [_values select _forEachIndex] call _value],
            [AARMA_FIELD_HELD, (_entity get3DENAttribute _x) call _value]
        ];
    } forEach _names;
};
_response set [AARMA_FIELD_FOUND, _found];
_response set [AARMA_FIELD_KIND, _kind];
_response set [AARMA_FIELD_WRITES, _writes];
[_ticket, _response] call (uiNamespace getVariable "aarma_fnc_complete");
