#include "..\protocol.hpp"

params ["_entry"];

private _registration = (uiNamespace getVariable ["aarma_registration", 0]) + 1;
uiNamespace setVariable ["aarma_registration", _registration];
uiNamespace setVariable ["aarma_generation", (uiNamespace getVariable ["aarma_generation", 0]) + 1];
uiNamespace setVariable ["aarma_hello", []];
uiNamespace setVariable ["aarma_partial", []];

if (isMultiplayer || {!hasInterface}) exitWith {
    [] call (uiNamespace getVariable "aarma_fnc_suspend");
};
if (_entry == "debriefing" && {!(uiNamespace getVariable ["aarma_debriefAllowed", false])}) exitWith {};

addMissionEventHandler ["EachFrame", {
    if ((_thisArgs select 0) != (uiNamespace getVariable "aarma_registration")) exitWith {
        removeMissionEventHandler ["EachFrame", _thisEventHandler];
    };
    [] call (uiNamespace getVariable "aarma_fnc_pump");
}, [_registration]];

addMissionEventHandler ["ExtensionCallback", {
    if ((_thisArgs select 0) != (uiNamespace getVariable "aarma_registration")) exitWith {
        removeMissionEventHandler ["ExtensionCallback", _thisEventHandler];
    };
    params ["_extension", "_function"];
    if (_extension == "aarma" && {_function == AARMA_WAKE}) then {
        [] call (uiNamespace getVariable "aarma_fnc_pump");
    };
}, [_registration]];
