// Records every ScriptError event with when it arrived and which request,
// if any, was running, so later requests can read the list back.
private _tag = _this select ((count _this) - 1);
private _full = (_this select [0, (count _this) - 1]) apply {
    if (_x isEqualType "") then {_x} else {str _x}
};
private _arguments = _full apply {_x select [0, 500]};
private _lengths = _full apply {count _x};

private _errors = uiNamespace getVariable ["aarma_spike_errors", []];
uiNamespace setVariable ["aarma_spike_errors", _errors];
private _running = uiNamespace getVariable ["aarma_spike_running", ""];
_errors pushBack [count _errors, diag_frameNo, diag_tickTime, _tag, _running, _arguments, _lengths];

diag_log text format [
    "[aarma-spike] scriptError seq=%1 frame=%2 tag=%3 running=%4 argc=%5 first=%6",
    (count _errors) - 1, diag_frameNo, _tag, _running, count _arguments, _arguments select 0
];
