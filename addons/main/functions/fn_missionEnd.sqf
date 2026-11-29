#include "..\protocol.hpp"
#include "..\recording.hpp"

params ["_ticket", "", "", "", "_response"];
if !(_this call (uiNamespace getVariable "aarma_fnc_admitPreview")) exitWith {};

// Ending a mission whose clock has not started leaves the preview stuck
// with no debriefing, so until then this does nothing and says so.
private _started = time > 0;
// Display 58 is the screen the game opens over a mission whose player died.
// While it is open endMission does nothing; closing it as its END button
// does returns the game to the editor.
private _deathScreen = findDisplay 58;
_response set [AARMA_FIELD_ENDED, _started];
_response set [AARMA_FIELD_CLOCK_STARTED, _started];
_response set [AARMA_FIELD_DEATH_SCREEN_CLOSED, _started && {!isNull _deathScreen}];
[_ticket, _response] call (uiNamespace getVariable "aarma_fnc_complete");
if (_started) then {
    // The recording must tell this ending from one the mission reached:
    // endMission raises the same Ended event a completed mission does.
    [AARMA_REC_KIND_BRIDGE_END, []] call (uiNamespace getVariable "aarma_fnc_recordEvent");
    if (isNull _deathScreen) then {
        endMission "END1";
    } else {
        _deathScreen closeDisplay 2;
    };
};
