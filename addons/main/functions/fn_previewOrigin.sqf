#include "..\protocol.hpp"

params ["_ticket", "", "", "", "_response"];
if !(_this call (uiNamespace getVariable "aarma_fnc_admit")) exitWith {};
// The recorded origin outlives its preview, so a debriefing of a mission
// played from the main menu must not report it.
if (!is3DENPreview) exitWith {
    [_ticket, _response, AARMA_NOT_EDITOR_PREVIEW] call (uiNamespace getVariable "aarma_fnc_reject");
};
if !([_ticket] call (uiNamespace getVariable "aarma_fnc_claim")) exitWith {};

_response set [AARMA_FIELD_PREVIEW_SERIAL, uiNamespace getVariable "aarma_previews"];
_response set [AARMA_FIELD_START_REQUEST_ID, uiNamespace getVariable ["aarma_preview_origin", ""]];
[_ticket, _response] call (uiNamespace getVariable "aarma_fnc_complete");
