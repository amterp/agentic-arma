[true] call (uiNamespace getVariable "aarma_fnc_cameraCapture");
if (uiNamespace getVariable ["aarma_process", ""] != "") then {
    "aarma" callExtension ["stop", []];
};
uiNamespace setVariable ["aarma_process", ""];
uiNamespace setVariable ["aarma_mode", ""];
uiNamespace setVariable ["aarma_partial", []];
uiNamespace setVariable ["aarma_hello", []];
uiNamespace setVariable ["aarma_execution", createHashMap];
uiNamespace setVariable ["aarma_debriefAllowed", false];
uiNamespace setVariable ["aarma_nextStart_s", 0];
uiNamespace setVariable ["aarma_preview_pending", []];
uiNamespace setVariable ["aarma_preview_candidate", []];
uiNamespace setVariable ["aarma_watch_until_tick_s", -1];
