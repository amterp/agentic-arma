// Runs one request's SQF text and hands the result back to the extension.
params ["_data", "_via", "_tag"];

if (isMultiplayer) exitWith {};

private _separator = _data find "|";
private _id = _data select [0, _separator];
private _code = _data select [_separator + 1];

private _handled = uiNamespace getVariable ["aarma_spike_handled", createHashMap];
uiNamespace setVariable ["aarma_spike_handled", _handled];
if (_id in _handled) exitWith {};
_handled set [_id, true];

private _result = call compile _code;
private _text = if (isNil "_result") then {"<nil>"} else {str _result};

"aarma_spike" callExtension ["reply", [
    _id, _text, _via, _tag, call (uiNamespace getVariable "aarma_spike_fnc_context")
]];
