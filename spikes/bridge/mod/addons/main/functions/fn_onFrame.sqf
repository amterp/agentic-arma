params ["_tag"];

// A request runs inside one frame. If one is still marked as running when
// the next frame starts, an error ended the script that was running it
// before it could reply, so the reply is sent from here.
private _aborted = uiNamespace getVariable ["aarma_spike_running", ""];
if (_aborted != "") then {
    uiNamespace setVariable ["aarma_spike_running", ""];
    private _mine = (uiNamespace getVariable ["aarma_spike_errors", []]) select {(_x select 4) == _aborted};
    private _first = if (_mine isEqualTo []) then {""} else {(_mine select 0) select 5 select 0};
    diag_log text format ["[aarma-spike] aborted %1", _aborted];
    "aarma_spike" callExtension ["reply", [
        _aborted, "<aborted>", "frame-after", _tag,
        call (uiNamespace getVariable "aarma_spike_fnc_context"),
        format ["errorsDuring=%1 (all handlers) first=%2", count _mine, _first]
    ]];
};
private _request = "aarma_spike" callExtension "poll";
if (_request != "") then {
    [_request, "poll", _tag] call (uiNamespace getVariable "aarma_spike_fnc_run");
};
