#include "..\protocol.hpp"

params ["_ticket", "", "", "_request", "_response"];
if !(_this call (uiNamespace getVariable "aarma_fnc_admit")) exitWith {};

private _sections = _request get AARMA_FIELD_SECTIONS;
private _names = _request get AARMA_FIELD_ATTRIBUTES;
private _values = _request get AARMA_FIELD_VALUES;
if (!([_sections, _names] call (uiNamespace getVariable "aarma_fnc_edenMissionNames")) || {isNil "_values"} ||
    {!(_values isEqualType [])} || {count _values != count _names} || {_values findIf {isNil "_x"} >= 0}) exitWith {
    [_ticket, _response, AARMA_INVALID_ARGUMENTS] call (uiNamespace getVariable "aarma_fnc_reject");
};
if !([_ticket] call (uiNamespace getVariable "aarma_fnc_claim")) exitWith {};

private _triples = [];
{
    _triples pushBack [_sections select _forEachIndex, _x, _values select _forEachIndex];
} forEach _names;
collect3DENHistory {
    set3DENMissionAttributes _triples;
};
private _value = uiNamespace getVariable "aarma_fnc_value";
private _writes = [];
{
    private _section = _sections select _forEachIndex;
    _writes pushBack createHashMapFromArray [
        [AARMA_FIELD_SECTION, _section],
        [AARMA_FIELD_ATTRIBUTE, _x],
        [AARMA_FIELD_RECEIVED, [_values select _forEachIndex] call _value],
        [AARMA_FIELD_HELD, [_section get3DENMissionAttribute _x] call _value]
    ];
} forEach _names;
_response set [AARMA_FIELD_WRITES, _writes];
[_ticket, _response] call (uiNamespace getVariable "aarma_fnc_complete");
