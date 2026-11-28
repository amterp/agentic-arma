#include "..\protocol.hpp"

params ["_ticket", "", "", "", "_response"];
if !(_this call (uiNamespace getVariable "aarma_fnc_admitPreview")) exitWith {};

// Ending a mission whose clock has not started leaves the preview stuck
// with no debriefing, so until then this does nothing and says so.
private _started = time > 0;
_response set [AARMA_FIELD_ENDED, _started];
_response set [AARMA_FIELD_CLOCK_STARTED, _started];
[_ticket, _response] call (uiNamespace getVariable "aarma_fnc_complete");
if (_started) then {
    endMission "END1";
};
