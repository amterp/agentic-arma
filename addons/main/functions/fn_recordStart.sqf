#include "..\recording.hpp"

// Starts the playthrough recorder for the mission being loaded. It runs at
// preInit, before object inits and init.sqf, so their script errors are
// recorded. Events are held until the first frame with a player, when
// fn_recordTick opens the recording. Nothing here depends on the bridge's
// pipe, so a game started any way is recorded.
if (isMultiplayer || {!hasInterface} || {is3DEN}) exitWith {};
if (missionNamespace getVariable ["aarma_rec_started", false]) exitWith {};
missionNamespace setVariable ["aarma_rec_started", true];
missionNamespace setVariable ["aarma_rec_state", "held"];
missionNamespace setVariable ["aarma_rec_held", []];
missionNamespace setVariable ["aarma_rec_seen", createHashMap];
missionNamespace setVariable ["aarma_rec_last", createHashMap];
missionNamespace setVariable ["aarma_rec_errors", 0];
missionNamespace setVariable ["aarma_rec_due", [0, 0, 0]];
missionNamespace setVariable ["aarma_rec_combat", [0, createHashMap, createHashMap, createHashMap]];

addMissionEventHandler ["ProjectileCreated", {
    [AARMA_REC_KIND_SHOT, _this] call (uiNamespace getVariable "aarma_fnc_recordCombat");
}];

addMissionEventHandler ["Map", {
    params ["_open", "_forced"];
    [AARMA_REC_KIND_MAP, [
        [AARMA_REC_FIELD_ACTION, ["close", "open"] select _open],
        [AARMA_REC_FIELD_MODE, ["", "forced"] select _forced]
    ]] call (uiNamespace getVariable "aarma_fnc_recordEvent");
}];

// The same token goes into the game's report and the recording's first
// line, so a reader can find where this mission begins in the report.
private _marker = format ["%1%2", floor random 1000000, floor random 1000000];
missionNamespace setVariable ["aarma_rec_marker", _marker];
diag_log text format ["aarma playthrough marker %1", _marker];

addMissionEventHandler ["ScriptError", {
    params ["_message", "_file", "_line"];
    private _count = (missionNamespace getVariable ["aarma_rec_errors", 0]) + 1;
    missionNamespace setVariable ["aarma_rec_errors", _count];
    if (_count > AARMA_REC_MAX_SCRIPT_ERRORS + 1) exitWith {};
    if (_count == AARMA_REC_MAX_SCRIPT_ERRORS + 1) exitWith {
        [AARMA_REC_KIND_SCRIPT_ERROR_LIMIT, []] call (uiNamespace getVariable "aarma_fnc_recordEvent");
    };
    private _cut = uiNamespace getVariable "aarma_fnc_recordCut";
    [AARMA_REC_KIND_SCRIPT_ERROR, [
        [AARMA_REC_FIELD_MESSAGE, [_message, AARMA_REC_MAX_TEXT_CHARS] call _cut],
        [AARMA_REC_FIELD_FILE, [_file, AARMA_REC_MAX_NAME_CHARS] call _cut],
        [AARMA_REC_FIELD_LINE, _line toFixed 0]
    ]] call (uiNamespace getVariable "aarma_fnc_recordEvent");
}];

addMissionEventHandler ["EntityKilled", {
    params ["_killed", "_killer", "_instigator"];
    // Buildings and props die too; only people and vehicles are followed.
    if !(_killed isKindOf "AllVehicles") exitWith {};
    private _entity = uiNamespace getVariable "aarma_fnc_recordEntity";
    [AARMA_REC_KIND_KILL, [
        [AARMA_REC_FIELD_KILLED_ID, [_killed] call _entity],
        [AARMA_REC_FIELD_KILLER_ID, [_killer] call _entity],
        [AARMA_REC_FIELD_INSTIGATOR_ID, [_instigator] call _entity]
    ]] call (uiNamespace getVariable "aarma_fnc_recordEvent");
}];

addMissionEventHandler ["Ended", {
    params ["_endType"];
    [AARMA_REC_KIND_ENDED, [
        [AARMA_REC_FIELD_ENDING, [_endType, AARMA_REC_MAX_NAME_CHARS] call (uiNamespace getVariable "aarma_fnc_recordCut")]
    ]] call (uiNamespace getVariable "aarma_fnc_recordEvent");
}];

addMusicEventHandler ["MusicStart", {
    params ["_trackClass"];
    [AARMA_REC_KIND_MUSIC, [
        [AARMA_REC_FIELD_TRACK_CLASS, [_trackClass, AARMA_REC_MAX_NAME_CHARS] call (uiNamespace getVariable "aarma_fnc_recordCut")],
        [AARMA_REC_FIELD_ACTION, "start"]
    ]] call (uiNamespace getVariable "aarma_fnc_recordEvent");
}];

addMusicEventHandler ["MusicStop", {
    params ["_trackClass"];
    [AARMA_REC_KIND_MUSIC, [
        [AARMA_REC_FIELD_TRACK_CLASS, [_trackClass, AARMA_REC_MAX_NAME_CHARS] call (uiNamespace getVariable "aarma_fnc_recordCut")],
        [AARMA_REC_FIELD_ACTION, "stop"]
    ]] call (uiNamespace getVariable "aarma_fnc_recordEvent");
}];

// What the mission says to the player. The engine's chat line does not open
// in single player, so nothing here is typed by the player.
addMissionEventHandler ["HandleChatMessage", {
    params ["_channel", "", "_from", "_text", "_person", "", "", "", "_typed"];
    private _cut = uiNamespace getVariable "aarma_fnc_recordCut";
    [AARMA_REC_KIND_CHAT, [
        [AARMA_REC_FIELD_CHANNEL, _channel toFixed 0],
        [AARMA_REC_FIELD_FROM, [_from, AARMA_REC_MAX_NAME_CHARS] call _cut],
        [AARMA_REC_FIELD_TEXT, [_text, AARMA_REC_MAX_TEXT_CHARS] call _cut],
        [AARMA_REC_FIELD_UNIT_ID, [_person] call (uiNamespace getVariable "aarma_fnc_recordEntity")],
        [AARMA_REC_FIELD_TYPED, str _typed]
    ]] call (uiNamespace getVariable "aarma_fnc_recordEvent");
    false
}];

addMissionEventHandler ["EachFrame", {
    [] call (uiNamespace getVariable "aarma_fnc_recordTick");
}];
