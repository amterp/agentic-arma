#include "..\protocol.hpp"

params ["_ticket", "", "", "_request", "_response"];
if !(_this call (uiNamespace getVariable "aarma_fnc_admit")) exitWith {};

private _name = _request getOrDefault [AARMA_FIELD_CONNECTION, ""];
private _fromIDs = _request getOrDefault [AARMA_FIELD_FROM_IDS, []];
private _toID = _request getOrDefault [AARMA_FIELD_TO_ID, -1];
private _remove = _request getOrDefault [AARMA_FIELD_REMOVE, false];
private _validID = uiNamespace getVariable "aarma_fnc_edenID";
private _reject = uiNamespace getVariable "aarma_fnc_reject";
private _rule = [];
if (!isNil "_name" && {_name isEqualType ""}) then {
    private _rules = AARMA_EDEN_CONNECTIONS;
    private _index = _rules findIf {(_x select 0) isEqualTo _name};
    if (_index >= 0) then {
        _rule = _rules select _index;
    };
};
if (count _rule == 0 || {!([_toID] call _validID)} || {isNil "_remove"} || {!(_remove isEqualType true)} ||
    {isNil "_fromIDs"} || {!(_fromIDs isEqualType [])} || {count _fromIDs == 0} || {count _fromIDs > (_rule select 4)} ||
    {_fromIDs findIf {!([_x] call _validID)} >= 0} || {count (_fromIDs arrayIntersect _fromIDs) != count _fromIDs} ||
    {_toID in _fromIDs}) exitWith {
    [_ticket, _response, AARMA_INVALID_ARGUMENTS] call _reject;
};
if !([_ticket] call (uiNamespace getVariable "aarma_fnc_claim")) exitWith {};

_rule params ["", "_class", "_fromKinds", "_toKinds"];
private _to = get3DENEntity _toID;
private _from = _fromIDs apply {get3DENEntity _x};
if (_to isEqualTo -1 || {_from findIf {_x isEqualTo -1} >= 0}) exitWith {
    [_ticket, _response, AARMA_UNKNOWN_EDEN_ENTITY] call _reject;
};
// The engine stores a connection between any two entities, so the kinds
// are checked here.
private _kindOf = uiNamespace getVariable "aarma_fnc_edenKind";
private _toKind = [_to] call _kindOf;
private _kinds = _from apply {[_x] call _kindOf};
if (!(_toKind in _toKinds) || {_kinds findIf {!(_x in _fromKinds)} >= 0}) exitWith {
    [_ticket, _response, AARMA_WRONG_CONNECTION_KINDS] call _reject;
};

private _connected = {
    _from apply {
        (get3DENConnections _x) findIf {(_x select 0) == _class && {get3DENEntityID (_x select 1) == _toID}} >= 0
    }
};
private _before = call _connected;
collect3DENHistory {
    if (_remove) then {
        remove3DENConnection [_class, _from, _to];
    } else {
        add3DENConnection [_class, _from, _to];
    };
};
private _after = call _connected;
private _ends = [];
{
    _ends pushBack createHashMapFromArray [
        [AARMA_FIELD_ENTITY_ID, _x toFixed 0],
        [AARMA_FIELD_KIND, _kinds select _forEachIndex],
        [AARMA_FIELD_CONNECTED_BEFORE, _before select _forEachIndex],
        [AARMA_FIELD_CONNECTED_AFTER, _after select _forEachIndex]
    ];
} forEach _fromIDs;
_response set [AARMA_FIELD_TO_KIND, _toKind];
_response set [AARMA_FIELD_ENDS, _ends];
[_ticket, _response] call (uiNamespace getVariable "aarma_fnc_complete");
