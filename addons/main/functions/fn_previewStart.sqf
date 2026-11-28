#include "..\protocol.hpp"

params ["_ticket", "", "", "", "_response"];
if !(_this call (uiNamespace getVariable "aarma_fnc_admit")) exitWith {};
if !([_ticket] call (uiNamespace getVariable "aarma_fnc_claim")) exitWith {};

// Reply first: starting the preview leaves the state this request was for.
_response set [AARMA_FIELD_PREVIEW_SERIAL, uiNamespace getVariable "aarma_previews"];
[_ticket, _response] call (uiNamespace getVariable "aarma_fnc_complete");
do3DENAction "MissionPreview";
