#include "..\protocol.hpp"

params ["_ticket", "", "", "", "_response"];
if !(_this call (uiNamespace getVariable "aarma_fnc_admit")) exitWith {};
if !([_ticket] call (uiNamespace getVariable "aarma_fnc_claim")) exitWith {};

_response set [AARMA_FIELD_MISSION_NAME, missionName];
_response set [AARMA_FIELD_WORLD, worldName];
_response set [AARMA_FIELD_MISSION_DIR, getMissionPath ""];
_response set [AARMA_FIELD_SAVE_COUNT, uiNamespace getVariable "aarma_saves"];
[_ticket, _response] call (uiNamespace getVariable "aarma_fnc_complete");
