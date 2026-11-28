#include "..\protocol.hpp"

params ["_ticket", "", "", "", "_response"];
if !(_this call (uiNamespace getVariable "aarma_fnc_admit")) exitWith {};
if !([_ticket] call (uiNamespace getVariable "aarma_fnc_claim")) exitWith {};

_response set [AARMA_FIELD_PREVIEW_SERIAL, uiNamespace getVariable "aarma_previews"];
_response set [AARMA_FIELD_FROM_EDITOR, is3DENPreview];
_response set [AARMA_FIELD_CLOCK_STARTED, time > 0];
[_ticket, _response] call (uiNamespace getVariable "aarma_fnc_complete");
