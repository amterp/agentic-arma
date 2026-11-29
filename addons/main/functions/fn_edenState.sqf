#include "..\protocol.hpp"

params ["_ticket", "", "", "", "_response"];
if !(_this call (uiNamespace getVariable "aarma_fnc_admit")) exitWith {};
if !([_ticket] call (uiNamespace getVariable "aarma_fnc_claim")) exitWith {};

private _state = call (uiNamespace getVariable "aarma_fnc_editorState");
_response set [AARMA_FIELD_MISSION_DIR, _state get AARMA_FIELD_EXPECT_MISSION_DIR];
_response set [AARMA_FIELD_LOAD_SERIAL, _state get AARMA_FIELD_EXPECT_LOAD_SERIAL];
_response set [AARMA_FIELD_CHANGE_SERIAL, _state get AARMA_FIELD_EXPECT_CHANGE_SERIAL];
_response set [AARMA_FIELD_CLEAN_SERIAL, uiNamespace getVariable ["aarma_clean", 0]];
_response set [AARMA_FIELD_SAVE_COUNT, uiNamespace getVariable "aarma_saves"];
_response set [AARMA_FIELD_PROFILE_NAME, profileName];
[_ticket, _response] call (uiNamespace getVariable "aarma_fnc_complete");
