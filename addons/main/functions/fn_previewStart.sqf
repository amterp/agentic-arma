#include "..\protocol.hpp"

params ["_ticket", "", "", "", "_response"];
if !(_this call (uiNamespace getVariable "aarma_fnc_admit")) exitWith {};
if !([_ticket] call (uiNamespace getVariable "aarma_fnc_claim")) exitWith {};

// Reply first: starting the preview leaves the state this request was for.
_response set [AARMA_FIELD_PREVIEW_SERIAL, uiNamespace getVariable "aarma_previews"];
[_ticket, _response] call (uiNamespace getVariable "aarma_fnc_complete");
// A preview is this request's only if Eden announces it while this call
// runs: a start that comes to nothing must not name a later preview.
uiNamespace setVariable ["aarma_preview_calling", _response get AARMA_FIELD_ID];
do3DENAction "MissionPreview";
uiNamespace setVariable ["aarma_preview_calling", ""];
