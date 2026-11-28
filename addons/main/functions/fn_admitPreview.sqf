#include "..\protocol.hpp"

// Admits a request written for one preview started from the editor.
params ["_ticket", "", "", "_request", "_response"];
if !(_this call (uiNamespace getVariable "aarma_fnc_admit")) exitWith {false};

private _serial = _request getOrDefault [AARMA_FIELD_PREVIEW_SERIAL, -1];
if (!is3DENPreview) exitWith {
    [_ticket, _response, AARMA_NOT_EDITOR_PREVIEW] call (uiNamespace getVariable "aarma_fnc_reject");
    false
};
if (isNil "_serial" || {_serial isNotEqualTo (uiNamespace getVariable "aarma_previews")}) exitWith {
    [_ticket, _response, AARMA_WRONG_PREVIEW] call (uiNamespace getVariable "aarma_fnc_reject");
    false
};
[_ticket] call (uiNamespace getVariable "aarma_fnc_claim")
