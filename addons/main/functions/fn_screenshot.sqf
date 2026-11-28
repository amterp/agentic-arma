#include "..\protocol.hpp"

params ["_ticket", "", "", "_request", "_response"];
if !(_this call (uiNamespace getVariable "aarma_fnc_admit")) exitWith {};

private _fileName = _request getOrDefault [AARMA_FIELD_FILE_NAME, ""];
if (isNil "_fileName" || {!(_fileName isEqualType "")} || {_fileName == ""}) exitWith {
    [_ticket, _response, AARMA_INVALID_ARGUMENTS] call (uiNamespace getVariable "aarma_fnc_reject");
};
if !([_ticket] call (uiNamespace getVariable "aarma_fnc_claim")) exitWith {};

_response set [AARMA_FIELD_ACCEPTED, screenshot _fileName];
_response set [AARMA_FIELD_PROFILE_NAME, profileName];
[_ticket, _response] call (uiNamespace getVariable "aarma_fnc_complete");
