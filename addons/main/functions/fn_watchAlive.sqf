#include "..\protocol.hpp"

// A watching agent's heartbeat. The message box reads the time it sets to
// tell the player whether a request reaches anyone.
params ["_ticket", "", "", "", "_response"];
if !(_this call (uiNamespace getVariable "aarma_fnc_admit")) exitWith {};
if !([_ticket] call (uiNamespace getVariable "aarma_fnc_claim")) exitWith {};

uiNamespace setVariable ["aarma_watch_until_tick_s", diag_tickTime + AARMA_WATCH_ALIVE_S];
_response set [AARMA_FIELD_RECORDING_ID, uiNamespace getVariable ["aarma_rec_id", ""]];
[_ticket, _response] call (uiNamespace getVariable "aarma_fnc_complete");
