params ["_name", "_function", "_data", "_tag"];
if (_name != "aarma_spike") exitWith {};

switch (_function) do {
    case "tick": {
        diag_log text format [
            "[aarma-spike] tick n=%1 tag=%2 %3",
            _data, _tag, call (uiNamespace getVariable "aarma_spike_fnc_context")
        ];
    };
    case "req": {
        [_data, "cb", _tag] call (uiNamespace getVariable "aarma_spike_fnc_run");
    };
    case "burst": {
        // Several registrations can be alive at once; count each event once.
        private _seen = uiNamespace getVariable "aarma_spike_burstSeen";
        private _sequence = _data select [0, _data find "|"];
        if (_sequence in _seen) exitWith {};
        _seen set [_sequence, count _data];
        private _perFrame = uiNamespace getVariable "aarma_spike_burstPerFrame";
        _perFrame set [diag_frameNo, (_perFrame getOrDefault [diag_frameNo, 0]) + 1];
    };
};
