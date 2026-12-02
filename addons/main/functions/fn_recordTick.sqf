#include "..\protocol.hpp"
#include "..\recording.hpp"

// Runs every frame of a mission. It opens the recording on the first frame
// of a preview or single-player mission that has a player, then takes each
// sample when the mission clock reaches its time. Pause transitions use
// frames because the mission clock stops during a pause.
private _state = missionNamespace getVariable ["aarma_rec_state", "off"];
if (_state == "off") exitWith {};

if (_state == "held") exitWith {
    // fn_mode tells a mission from the main menu's background scene, which
    // also runs preInit.
    private _mode = [] call (uiNamespace getVariable "aarma_fnc_mode");
    if !(_mode in [AARMA_MODE_PREVIEW, AARMA_MODE_SINGLE_PLAYER]) exitWith {};
    if (isNull player) exitWith {};

    private _cut = uiNamespace getVariable "aarma_fnc_recordCut";
    private _open = createHashMapFromArray [
        ["k", AARMA_REC_KIND_OPEN],
        [AARMA_REC_FIELD_MISSION_NAME, [missionName, AARMA_REC_MAX_NAME_CHARS] call _cut],
        [AARMA_REC_FIELD_MISSION_SOURCE, [missionNameSource, AARMA_REC_MAX_NAME_CHARS] call _cut],
        [AARMA_REC_FIELD_BRIEFING_NAME, [briefingName, AARMA_REC_MAX_NAME_CHARS] call _cut],
        [AARMA_REC_FIELD_WORLD, worldName],
        [AARMA_REC_FIELD_MISSION_DIR, [getMissionPath "", AARMA_REC_MAX_TEXT_CHARS] call _cut],
        [AARMA_REC_FIELD_IN_PREVIEW, str is3DENPreview],
        [AARMA_REC_FIELD_REPORT_MARKER, missionNamespace getVariable ["aarma_rec_marker", ""]],
        [AARMA_REC_FIELD_GAME_VERSION, ((productVersion select 2) / 100) toFixed 2],
        [AARMA_REC_FIELD_GAME_BUILD, (productVersion select 3) toFixed 0],
        [AARMA_REC_FIELD_MODS, (getLoadedModsInfo select [0, AARMA_REC_MAX_MODS]) apply {
            [[_x select 0, AARMA_REC_MAX_NAME_CHARS] call _cut, _x select 6]
        }],
        [AARMA_REC_FIELD_MISSION_DATE, (date apply {_x toFixed 0}) joinString " "],
        [AARMA_REC_FIELD_ACC_TIME, accTime toFixed 2],
        [AARMA_REC_FIELD_UTC, (systemTimeUTC apply {_x toFixed 0}) joinString " "],
        [AARMA_REC_FIELD_SIM_S, time toFixed 3]
    ];
    // The editor's counts outlive a preview, so they are read only in one:
    // a mission played from the menu must not carry an earlier preview's.
    if (is3DENPreview) then {
        _open set [AARMA_REC_FIELD_PREVIEW_SERIAL, (uiNamespace getVariable ["aarma_previews", 0]) toFixed 0];
        _open set [AARMA_REC_FIELD_PREVIEW_REQUEST_ID, uiNamespace getVariable ["aarma_preview_origin", ""]];
        _open set [AARMA_REC_FIELD_EDITOR_UNSAVED, str (uiNamespace getVariable ["aarma_preview_unsaved", true])];
    };
    // The player's entity line is held with the other early events, so the
    // ID is known for the first line before any line is written.
    _open set [AARMA_REC_FIELD_PLAYER_ID, [player] call (uiNamespace getVariable "aarma_fnc_recordEntity")];
    missionNamespace setVariable ["aarma_rec_player", player];

    ("aarma" callExtension ["rec_open", [AARMA_REC_FORMAT, toJSON _open]]) params ["_answer", "_code"];
    if (_code != 0) exitWith {
        missionNamespace setVariable ["aarma_rec_state", "off"];
        if (_answer == "full") then {
            systemChat "aarma: this playthrough is not recorded, because the playthrough directory is full. Free room with: aarma playthrough prune";
        };
    };
    missionNamespace setVariable ["aarma_rec_state", "open"];
    uiNamespace setVariable ["aarma_rec_open", true];
    uiNamespace setVariable ["aarma_rec_id", _answer];
    uiNamespace setVariable ["aarma_rec_screenshot_seq", 0];
    // Set here too, so a recording closed before its next frame does not
    // close on the clock of the mission before it.
    uiNamespace setVariable ["aarma_rec_sim_s", time];
    {
        "aarma" callExtension ["rec", [AARMA_REC_FORMAT, toJSON _x]];
    } forEach (missionNamespace getVariable ["aarma_rec_held", []]);
    missionNamespace setVariable ["aarma_rec_held", []];
};

private _display = findDisplay 46;
if (!isNull _display && {!(_display getVariable ["aarma_rec_hooked", false])}) then {
    _display setVariable ["aarma_rec_hooked", true];
    _display displayAddEventHandler ["KeyDown", {
        ["key", _this] call (uiNamespace getVariable "aarma_fnc_recordFeedback")
    }];
    _display displayAddEventHandler ["Unload", {
        [] call (uiNamespace getVariable "aarma_fnc_recordClose");
    }];
};

private _paused = isGamePaused;
if (_paused isNotEqualTo (missionNamespace getVariable ["aarma_rec_paused", false])) then {
    if (_paused) then {
        ["", false, 0, true] call (uiNamespace getVariable "aarma_fnc_recordCombatBudget");
    };
    missionNamespace setVariable ["aarma_rec_paused", _paused];
    [AARMA_REC_KIND_PAUSE, [
        [AARMA_REC_FIELD_ACTION, ["end", "start"] select _paused],
        [AARMA_REC_FIELD_MODE, ["", "menu"] select (!isNull findDisplay 49)]
    ]] call (uiNamespace getVariable "aarma_fnc_recordEvent");
};

// Read every frame and not with the samples: a mission that fails stops the
// mission clock, and no sample is due on a stopped clock. missionEnd is empty
// until the mission ends or the player dies, and is written on every change,
// since a failure can follow the player's death.
private _end = missionEnd;
if ((_end param [0, ""]) != "") then {
    // The third value changes after the first two and is not recorded.
    private _endText = str (_end select [0, 2]);
    private _last = missionNamespace getVariable "aarma_rec_last";
    if ((_last getOrDefault [AARMA_REC_KIND_MISSION_END, ""]) isNotEqualTo _endText) then {
        _last set [AARMA_REC_KIND_MISSION_END, _endText];
        [AARMA_REC_KIND_MISSION_END, [
            [AARMA_REC_FIELD_ENDING, [_end param [0, ""], AARMA_REC_MAX_NAME_CHARS] call (uiNamespace getVariable "aarma_fnc_recordCut")],
            [AARMA_REC_FIELD_FAILED, str (_end param [1, false])]
        ]] call (uiNamespace getVariable "aarma_fnc_recordEvent");
    };
};
// Kept for the close line, which Eden's preview-end event writes after the
// mission's own variables are gone.
uiNamespace setVariable ["aarma_rec_sim_s", time];

private _due = missionNamespace getVariable "aarma_rec_due";
private _sample = uiNamespace getVariable "aarma_fnc_recordSample";
{
    _x params ["_which", "_periodS"];
    if (time >= _due select _forEachIndex) then {
        _due set [_forEachIndex, (floor time) + _periodS];
        [_which] call _sample;
    };
} forEach [["player", AARMA_REC_PLAYER_PERIOD_S], ["fast", AARMA_REC_FAST_PERIOD_S], ["slow", AARMA_REC_SLOW_PERIOD_S]];
