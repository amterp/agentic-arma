#include "..\protocol.hpp"

params ["_ticket", "", "", "", "_response"];
if !(_this call (uiNamespace getVariable "aarma_fnc_admit")) exitWith {};
if !([_ticket] call (uiNamespace getVariable "aarma_fnc_claim")) exitWith {};

// Reply first: starting the preview leaves the state this request was for.
_response set [AARMA_FIELD_PREVIEW_SERIAL, uiNamespace getVariable "aarma_previews"];
[_ticket, _response] call (uiNamespace getVariable "aarma_fnc_complete");
// Eden announces the preview after this call returns, on the same frame.
// The announcement names this request only on this frame and only if the
// editor's change count has not moved, so a start that comes to nothing
// cannot name a later preview, nor one of a mission edited since.
uiNamespace setVariable ["aarma_preview_pending", [_response get AARMA_FIELD_ID, diag_frameNo, uiNamespace getVariable ["aarma_changes", 0]]];
uiNamespace setVariable ["aarma_preview_start_frame", diag_frameNo];
do3DENAction "MissionPreview";
