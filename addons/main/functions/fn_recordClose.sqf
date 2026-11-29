#include "..\recording.hpp"

// Ends the recording. It is called when the mission's display unloads and
// when Eden reports a preview's end, and only the first call does anything.
// The flag lives in uiNamespace because the mission's own variables are gone
// by the time Eden reports.
if !(uiNamespace getVariable ["aarma_rec_open", false]) exitWith {};
uiNamespace setVariable ["aarma_rec_open", false];
if ((missionNamespace getVariable ["aarma_rec_state", "off"]) == "open") then {
    [AARMA_REC_KIND_CLOSE, []] call (uiNamespace getVariable "aarma_fnc_recordEvent");
    missionNamespace setVariable ["aarma_rec_state", "off"];
};
"aarma" callExtension ["rec_close", []];
