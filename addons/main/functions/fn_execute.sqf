#include "..\protocol.hpp"

params ["_ticket", "_connection", "_mode", "_request", "_response", "_modes"];

if !(_this call (uiNamespace getVariable "aarma_fnc_admit")) exitWith {};

private _script = _request getOrDefault [AARMA_FIELD_SCRIPT, ""];
if (canSuspend || {isNil "_script"} || {!(_script isEqualType "")} || {_script == ""} || {_mode != call (uiNamespace getVariable "aarma_fnc_mode")}) exitWith {
    [_ticket, _response, "invalid script or unsupported game state"] call (uiNamespace getVariable "aarma_fnc_reject");
};
if !([_ticket] call (uiNamespace getVariable "aarma_fnc_claim")) exitWith {};

uiNamespace setVariable ["aarma_execution", createHashMapFromArray [
    ["ticket", _ticket], ["response", _response], ["frame", diag_frameNo], ["errors", []],
    ["truncated", false], ["errorHandler", uiNamespace getVariable ["aarma_errorHandler", false]]
]];

_script call {
    privateAll;
    private _result = [] call compile _this;
    if (isNil "_result") then {
        [false] call (uiNamespace getVariable "aarma_fnc_finishExec");
    } else {
        [false, _result] call (uiNamespace getVariable "aarma_fnc_finishExec");
    };
};
