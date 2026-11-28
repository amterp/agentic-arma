// A scheduled loop that polls the extension, started from a display's onLoad
// to learn whether scheduled script runs where no mission event handler does.
params ["_tag"];

_tag spawn {
    private _tag = _this;
    diag_log text format ["[aarma-spike] pollLoop started tag=%1", _tag];
    while {true} do {
        private _request = "aarma_spike" callExtension "poll";
        if (_request != "") then {
            [_request, "spawn", _tag] call (uiNamespace getVariable "aarma_spike_fnc_run");
        };
        uiSleep 0.02;
    };
};
