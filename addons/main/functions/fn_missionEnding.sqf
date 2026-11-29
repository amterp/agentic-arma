#include "..\protocol.hpp"

params ["_ticket", "", "", "", "_response"];
if !(_this call (uiNamespace getVariable "aarma_fnc_admit")) exitWith {};
if !([_ticket] call (uiNamespace getVariable "aarma_fnc_claim")) exitWith {};

// A completed mission raises the Ended event, kept by fn_register with the
// preview it ended. A failed one raises none and shows only in missionEnd,
// which is empty until the mission the game is in has ended.
(uiNamespace getVariable ["aarma_ended", [0, "", "", ""]]) params ["_serial", "_requestID", "_endType", "_time"];
private _now = missionEnd;
_response set [AARMA_FIELD_PREVIEW_SERIAL, uiNamespace getVariable "aarma_previews"];
_response set [AARMA_FIELD_ENDED_SERIAL, _serial];
_response set [AARMA_FIELD_ENDED_REQUEST_ID, _requestID];
_response set [AARMA_FIELD_ENDED_END_TYPE, _endType];
_response set [AARMA_FIELD_ENDED_TIME_S, _time];
_response set [AARMA_FIELD_END_TYPE, _now param [0, ""]];
_response set [AARMA_FIELD_FAILED, _now param [1, false]];
_response set [AARMA_FIELD_MISSION_TIME_S, time toFixed 3];
[_ticket, _response] call (uiNamespace getVariable "aarma_fnc_complete");
