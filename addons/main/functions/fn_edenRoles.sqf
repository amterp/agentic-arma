#include "..\protocol.hpp"

params ["_ticket", "", "", "_request", "_response"];
if !(_this call (uiNamespace getVariable "aarma_fnc_admit")) exitWith {};

private _playerID = _request getOrDefault [AARMA_FIELD_PLAYER_ID, -1];
private _playable = _request get AARMA_FIELD_PLAYABLE_IDS;
private _notPlayable = _request get AARMA_FIELD_NOT_PLAYABLE_IDS;
private _validID = uiNamespace getVariable "aarma_fnc_edenID";
private _reject = uiNamespace getVariable "aarma_fnc_reject";
private _validList = {
    params ["_ids"];
    !isNil "_ids" && {_ids isEqualType []} && {count _ids <= AARMA_MAX_EDEN_GROUP_UNITS} && {_ids findIf {!([_x] call _validID)} < 0}
};
if (isNil "_playerID" || {_playerID isNotEqualTo -1 && {!([_playerID] call _validID)}} ||
    {isNil "_playable"} || {isNil "_notPlayable"} ||
    {!([_playable] call _validList)} || {!([_notPlayable] call _validList)} ||
    {count ((_playable + _notPlayable) arrayIntersect (_playable + _notPlayable)) != count _playable + count _notPlayable}) exitWith {
    [_ticket, _response, AARMA_INVALID_ARGUMENTS] call _reject;
};
if !([_ticket] call (uiNamespace getVariable "aarma_fnc_claim")) exitWith {};

private _namedIDs = _playable + _notPlayable;
if (_playerID >= 0) then {
    _namedIDs pushBackUnique _playerID;
};
private _named = _namedIDs apply {get3DENEntity _x};
if (_named findIf {!(_x isEqualType objNull) || {isNull _x} || {!(_x isKindOf "Man")}} >= 0) exitWith {
    [_ticket, _response, AARMA_UNKNOWN_EDEN_UNIT] call _reject;
};

private _more = false;
private _holds = {
    params ["_unit", "_attribute"];
    (_unit get3DENAttribute _attribute) isEqualTo [true]
};
private _read = {
    private _units = +_named;
    {
        if (!(_x in _named) && {_x isKindOf "Man"} && {[_x, "ControlSP"] call _holds || {[_x, "ControlMP"] call _holds}}) then {
            if (count _units < AARMA_MAX_EDEN_ROLES) then {
                _units pushBack _x;
            } else {
                _more = true;
            };
        };
    } forEach (all3DENEntities select 0);
    _units apply {
        createHashMapFromArray [
            [AARMA_FIELD_ENTITY_ID, (get3DENEntityID _x) toFixed 0],
            [AARMA_FIELD_PLAYER, [_x, "ControlSP"] call _holds],
            [AARMA_FIELD_PLAYABLE, [_x, "ControlMP"] call _holds]
        ]
    }
};
_response set [AARMA_FIELD_ROLES_BEFORE, call _read];
if (_named isNotEqualTo []) then {
    collect3DENHistory {
        {(get3DENEntity _x) set3DENAttribute ["ControlMP", true]} forEach _playable;
        {(get3DENEntity _x) set3DENAttribute ["ControlMP", false]} forEach _notPlayable;
        if (_playerID >= 0) then {
            (get3DENEntity _playerID) set3DENAttribute ["ControlSP", true];
        };
    };
};
_response set [AARMA_FIELD_ROLES_AFTER, call _read];
_response set [AARMA_FIELD_MORE, _more];
[_ticket, _response] call (uiNamespace getVariable "aarma_fnc_complete");
