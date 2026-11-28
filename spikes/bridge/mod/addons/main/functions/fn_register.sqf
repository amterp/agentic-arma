// Adds both delivery paths in the current state. Each registration carries a
// tag so the log shows which registrations are still delivering later.
params ["_where"];

// The project is single-player only: in multiplayer the bridge never starts.
if (isMultiplayer) exitWith {};

private _sequence = (uiNamespace getVariable ["aarma_spike_registrations", 0]) + 1;
uiNamespace setVariable ["aarma_spike_registrations", _sequence];
private _tag = format ["%1#%2", _where, _sequence];

private _started = "aarma_spike" callExtension "start";
private _callbackId = addMissionEventHandler [
    "ExtensionCallback",
    {(_this + _thisArgs) call (uiNamespace getVariable "aarma_spike_fnc_onCallback")},
    [_tag]
];
private _frameId = addMissionEventHandler [
    "EachFrame",
    {_thisArgs call (uiNamespace getVariable "aarma_spike_fnc_onFrame")},
    [_tag]
];
private _errorId = addMissionEventHandler [
    "ScriptError",
    {(_this + _thisArgs) call (uiNamespace getVariable "aarma_spike_fnc_onScriptError")},
    [_tag]
];

diag_log text format [
    "[aarma-spike] register tag=%1 callbackId=%2 frameId=%3 errorId=%4 %5 start=(%6)",
    _tag, _callbackId, _frameId, _errorId, call (uiNamespace getVariable "aarma_spike_fnc_context"), _started
];
