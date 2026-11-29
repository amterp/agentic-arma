#include "..\protocol.hpp"

params ["_ticket", "", "", "", "_response"];
if !(_this call (uiNamespace getVariable "aarma_fnc_admit")) exitWith {};
if !([_ticket] call (uiNamespace getVariable "aarma_fnc_claim")) exitWith {};

["settle"] call (uiNamespace getVariable "aarma_fnc_editorCamera");
// Eden raises its mission-saved event inside the action, so the two counts
// bracket this save and no other.
_response set [AARMA_FIELD_SAVE_COUNT_BEFORE, uiNamespace getVariable "aarma_saves"];
do3DENAction "MissionSave";
_response set [AARMA_FIELD_SAVE_COUNT_AFTER, uiNamespace getVariable "aarma_saves"];
[_ticket, _response] call (uiNamespace getVariable "aarma_fnc_complete");
