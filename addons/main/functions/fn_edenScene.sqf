#include "..\protocol.hpp"

params ["_ticket", "", "", "_request", "_response"];
if !(_this call (uiNamespace getVariable "aarma_fnc_admit")) exitWith {};

private _kind = _request getOrDefault [AARMA_FIELD_KIND, ""];
private _after = _request getOrDefault [AARMA_FIELD_AFTER_ID, -2];
private _limit = _request getOrDefault [AARMA_FIELD_LIMIT, -1];
if (isNil "_kind" || {!(_kind in AARMA_EDEN_KINDS)} ||
    {isNil "_after"} || {_after isNotEqualTo -1 && {!([_after] call (uiNamespace getVariable "aarma_fnc_edenID"))}} ||
    {isNil "_limit"} || {!(_limit isEqualType 0)} || {_limit < 1} || {_limit > AARMA_MAX_EDEN_PAGE} || {_limit != floor _limit}) exitWith {
    [_ticket, _response, AARMA_INVALID_ARGUMENTS] call (uiNamespace getVariable "aarma_fnc_reject");
};
if !([_ticket] call (uiNamespace getVariable "aarma_fnc_claim")) exitWith {};

private _entities = all3DENEntities;
private _byID = createHashMap;
{
    private _entryKind = _x;
    if (_entryKind != "" && {_kind == "" || {_kind == _entryKind}}) then {
        {
            private _id = get3DENEntityID _x;
            if (_id > _after) then {
                _byID set [_id, [_x, _id, _entryKind]];
            };
        } forEach (_entities param [_forEachIndex, []]);
    };
} forEach AARMA_EDEN_KINDS;

private _ids = keys _byID;
_ids sort true;
private _read = uiNamespace getVariable "aarma_fnc_edenReadEntity";
private _rows = (_ids select [0, _limit]) apply {(_byID get _x) call _read};
_response set [AARMA_FIELD_ENTITIES, _rows];
_response set [AARMA_FIELD_MORE, count _ids > _limit];
[_ticket, _response] call (uiNamespace getVariable "aarma_fnc_complete");
