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
private _kind = "";
private _rows = [];
private _more = false;
if (_found) then {
    private _kindOf = uiNamespace getVariable "aarma_fnc_edenKind";
    _kind = [_entity] call _kindOf;
    private _connections = get3DENConnections _entity;
    _more = count _connections > AARMA_MAX_EDEN_CONNECTIONS;
    _rows = (_connections select [0, AARMA_MAX_EDEN_CONNECTIONS]) apply {
        createHashMapFromArray [
            [AARMA_FIELD_CONNECTION, _x select 0],
            [AARMA_FIELD_ENTITY_ID, (get3DENEntityID (_x select 1)) toFixed 0],
            [AARMA_FIELD_KIND, [_x select 1] call _kindOf]
        ]
    };
};
_response set [AARMA_FIELD_FOUND, _found];
_response set [AARMA_FIELD_KIND, _kind];
_response set [AARMA_FIELD_CONNECTIONS, _rows];
_response set [AARMA_FIELD_MORE, _more];
[_ticket, _response] call (uiNamespace getVariable "aarma_fnc_complete");
