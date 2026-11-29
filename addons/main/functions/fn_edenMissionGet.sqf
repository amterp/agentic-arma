#include "..\protocol.hpp"

params ["_ticket", "", "", "_request", "_response"];
if !(_this call (uiNamespace getVariable "aarma_fnc_admit")) exitWith {};

private _sections = _request get AARMA_FIELD_SECTIONS;
private _names = _request get AARMA_FIELD_ATTRIBUTES;
if !([_sections, _names] call (uiNamespace getVariable "aarma_fnc_edenMissionNames")) exitWith {
    [_ticket, _response, AARMA_INVALID_ARGUMENTS] call (uiNamespace getVariable "aarma_fnc_reject");
};
if !([_ticket] call (uiNamespace getVariable "aarma_fnc_claim")) exitWith {};

private _value = uiNamespace getVariable "aarma_fnc_value";
private _held = [];
{
    private _section = _sections select _forEachIndex;
    _held pushBack createHashMapFromArray [
        [AARMA_FIELD_SECTION, _section],
        [AARMA_FIELD_ATTRIBUTE, _x],
        [AARMA_FIELD_HELD, [_section get3DENMissionAttribute _x] call _value]
    ];
} forEach _names;
_response set [AARMA_FIELD_HELD_ATTRIBUTES, _held];
[_ticket, _response] call (uiNamespace getVariable "aarma_fnc_complete");
