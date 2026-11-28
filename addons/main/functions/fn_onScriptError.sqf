#include "..\protocol.hpp"

params ["_message", "_file", "_line", "_position"];

private _execution = uiNamespace getVariable ["aarma_execution", createHashMap];
if (count _execution == 0) exitWith {};
private _errors = _execution get "errors";
if (count _errors >= 16) exitWith {
    _execution set ["truncated", true];
};
if (count _message > 1024) then {
    _message = "message exceeds the bridge limit";
    _execution set ["truncated", true];
};
if (count _file > 1024) then {
    _file = "";
    _execution set ["truncated", true];
};
_errors pushBack createHashMapFromArray [
    [AARMA_FIELD_MESSAGE, _message], [AARMA_FIELD_FILE, _file],
    [AARMA_FIELD_LINE, _line toFixed 0], [AARMA_FIELD_POSITION_BYTES, _position toFixed 0]
];
