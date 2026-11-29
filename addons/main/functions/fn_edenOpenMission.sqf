#include "..\protocol.hpp"

params ["_ticket", "", "", "_request", "_response"];
if !(_this call (uiNamespace getVariable "aarma_fnc_admit")) exitWith {};
private _scenario = _request getOrDefault [AARMA_FIELD_SCENARIO, ""];
if (isNil "_scenario" || {!(_scenario isEqualType "")} || {_scenario == ""}) exitWith {
    [_ticket, _response, AARMA_INVALID_ARGUMENTS] call (uiNamespace getVariable "aarma_fnc_reject");
};
if !([_ticket] call (uiNamespace getVariable "aarma_fnc_claim")) exitWith {};

// The engine takes the request here and loads after this script returns,
// so the reply still describes the state the request was admitted in.
_response set [AARMA_FIELD_ACCEPTED, load3DENScenario _scenario];
[_ticket, _response] call (uiNamespace getVariable "aarma_fnc_complete");
