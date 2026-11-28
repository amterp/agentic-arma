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

// The markers bracket the request in the game's log, and the count of
// ScriptError events between them is the attribution being measured.
private _errors = uiNamespace getVariable ["aarma_spike_errors", []];
uiNamespace setVariable ["aarma_spike_errors", _errors];
private _errorsBefore = count _errors;
private _frameBefore = diag_frameNo;
uiNamespace setVariable ["aarma_spike_running", _id];
diag_log text format ["[aarma-spike] begin %1", _id];

private _result = call compile _code;

diag_log text format ["[aarma-spike] end %1", _id];
uiNamespace setVariable ["aarma_spike_running", ""];
private _text = if (isNil "_result") then {"<nil>"} else {str _result};

// Several registrations can be alive, each with its own ScriptError
// handler; count the events once, through the one that served this request.
private _during = (_errors select [_errorsBefore]) select {(_x select 3) == _tag};
private _errorSummary = format [
    "errorsDuring=%1 frames=%2..%3 first=%4",
    count _during, _frameBefore, diag_frameNo,
    if (_during isEqualTo []) then {""} else {(_during select 0) select 5 select 0}
];

"aarma_spike" callExtension ["reply", [
    _id, _text, _via, _tag, call (uiNamespace getVariable "aarma_spike_fnc_context"), _errorSummary
]];
