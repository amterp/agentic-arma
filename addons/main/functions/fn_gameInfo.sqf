#include "..\protocol.hpp"

params ["_ticket", "", "", "", "_response"];
if !(_this call (uiNamespace getVariable "aarma_fnc_admit")) exitWith {};
if !([_ticket] call (uiNamespace getVariable "aarma_fnc_claim")) exitWith {};

productVersion params ["", "", "_version", "_build", "_branch"];
_response set [AARMA_FIELD_VERSION_NUMBER, _version toFixed 0];
_response set [AARMA_FIELD_BUILD, _build toFixed 0];
_response set [AARMA_FIELD_BRANCH, _branch];
_response set [AARMA_FIELD_LANGUAGE, language];
_response set [AARMA_FIELD_WORLD_NAME, worldName];
_response set [AARMA_FIELD_WORLD_SIZE_M, [worldSize] call (uiNamespace getVariable "aarma_fnc_value")];
_response set [AARMA_FIELD_MODS, getLoadedModsInfo apply {
    createHashMapFromArray [
        [AARMA_FIELD_NAME, _x select 0], [AARMA_FIELD_DIR, _x select 1],
        [AARMA_FIELD_OFFICIAL, _x select 3], [AARMA_FIELD_HASH, _x select 5]
    ]
}];
[_ticket, _response] call (uiNamespace getVariable "aarma_fnc_complete");
