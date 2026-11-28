params ["_tag"];
private _request = "aarma_spike" callExtension "poll";
if (_request != "") then {
    [_request, "poll", _tag] call (uiNamespace getVariable "aarma_spike_fnc_run");
};
