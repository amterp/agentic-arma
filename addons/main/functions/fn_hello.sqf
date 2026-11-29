#include "..\protocol.hpp"

params ["_ticket", "_connection", "_mode", "_request", "_response"];

private _process = uiNamespace getVariable "aarma_process";
private _generation = (uiNamespace getVariable "aarma_generation") toFixed 0;
uiNamespace setVariable ["aarma_hello", [_response get AARMA_FIELD_ID, _connection, _mode, diag_tickTime]];

_response set [AARMA_FIELD_GAME_GENERATION, _process];
_response set [AARMA_FIELD_EDITOR_GENERATION, _generation];
_response set [AARMA_FIELD_MODE, _mode];
_response set [AARMA_FIELD_PAUSED, isGamePaused];
_response set [AARMA_FIELD_CAPABILITIES, AARMA_CAPABILITIES];
_response set [AARMA_FIELD_RECORDING_ID, uiNamespace getVariable ["aarma_rec_id", ""]];
[_ticket, _response] call (uiNamespace getVariable "aarma_fnc_reply");
