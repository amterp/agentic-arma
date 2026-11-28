#include "..\protocol.hpp"

params ["_entry"];

private _registration = (uiNamespace getVariable ["aarma_registration", 0]) + 1;
uiNamespace setVariable ["aarma_registration", _registration];
uiNamespace setVariable ["aarma_generation", (uiNamespace getVariable ["aarma_generation", 0]) + 1];
uiNamespace setVariable ["aarma_hello", []];
uiNamespace setVariable ["aarma_partial", []];
uiNamespace setVariable ["aarma_errorHandler", false];

if (isMultiplayer || {!hasInterface}) exitWith {
    [] call (uiNamespace getVariable "aarma_fnc_suspend");
};
if (_entry == "eden") then {
    private _eden = findDisplay 313;
    if (!isNull _eden && {!(_eden getVariable ["aarma_unloadHooked", false])}) then {
        _eden setVariable ["aarma_unloadHooked", true];
        // Eden's display stays loaded through a preview and unloads only
        // when the editor closes, where nothing else tells the addon to
        // stop serving.
        _eden displayAddEventHandler ["Unload", {
            [] call (uiNamespace getVariable "aarma_fnc_suspend");
        }];
    };
};
if (_entry == "debriefing" && {!(uiNamespace getVariable ["aarma_debriefAllowed", false])}) exitWith {};

addMissionEventHandler ["EachFrame", {
    if ((_thisArgs select 0) != (uiNamespace getVariable "aarma_registration")) exitWith {
        removeMissionEventHandler ["EachFrame", _thisEventHandler];
    };
    private _execution = uiNamespace getVariable ["aarma_execution", createHashMap];
    if (count _execution > 0 && {diag_frameNo != (_execution get "frame")}) then {
        [true] call (uiNamespace getVariable "aarma_fnc_finishExec");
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


private _errorHandler = addMissionEventHandler ["ScriptError", {
    if ((_thisArgs select 0) != (uiNamespace getVariable "aarma_registration")) exitWith {
        removeMissionEventHandler ["ScriptError", _thisEventHandler];
    };
    _this call (uiNamespace getVariable "aarma_fnc_onScriptError");
}, [_registration]];
uiNamespace setVariable ["aarma_errorHandler", _errorHandler >= 0];
