#include "..\recording.hpp"

// Ends the recording. It is called when the mission's display unloads and
// when Eden reports a preview's end, and only the first call does anything.
// The flag and the clock live in uiNamespace because the mission's own
// variables can be gone by the time Eden reports, and the close line must be
// written all the same.
if !(uiNamespace getVariable ["aarma_rec_open", false]) exitWith {};
["", false, 0, true] call (uiNamespace getVariable "aarma_fnc_recordCombatBudget");
uiNamespace setVariable ["aarma_rec_open", false];
uiNamespace setVariable ["aarma_rec_id", ""];
missionNamespace setVariable ["aarma_rec_state", "off"];
"aarma" callExtension ["rec", [AARMA_REC_FORMAT, toJSON createHashMapFromArray [
    ["k", AARMA_REC_KIND_CLOSE],
    [AARMA_REC_FIELD_SIM_S, (uiNamespace getVariable ["aarma_rec_sim_s", 0]) toFixed 3]
]]];
"aarma" callExtension ["rec_close", []];
