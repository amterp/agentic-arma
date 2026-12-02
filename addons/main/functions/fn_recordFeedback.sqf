#include "..\recording.hpp"

// The player's message box. The engine's chat line does not open in single
// player, so the addon opens its own one-line box on the key the player has
// bound to Chat and captures the scene at that moment.
params ["_action", "_arguments"];

if (_action == "key") exitWith {
    // Read at each press, so a rebinding takes effect.
    if (inputAction "Chat" <= 0 && {!((_arguments select 1) in (actionKeys "Chat"))}) exitWith {false};
    if (!isNull (uiNamespace getVariable ["aarma_rec_feedback", displayNull])) exitWith {true};
    // The mission clock at the moment the player decided to speak.
    missionNamespace setVariable ["aarma_rec_feedback_sim_s", time toFixed 3];
    missionNamespace setVariable ["aarma_rec_feedback_clock", time];
    private _recording = uiNamespace getVariable ["aarma_rec_id", ""];
    private _screenshotSeq = "";
    if (_recording != "") then {
        private _next = (uiNamespace getVariable ["aarma_rec_screenshot_seq", 0]) + 1;
        uiNamespace setVariable ["aarma_rec_screenshot_seq", _next];
        private _seq = _next toFixed 0;
        if (screenshot (format ["aarma\feedback\%1-%2.png", _recording, _seq])) then {
            _screenshotSeq = _seq;
        };
    };
    private _box = (_arguments select 0) createDisplay "aarma_feedback";
    _box setVariable ["aarma_rec_feedback_screenshot", [_recording, _screenshotSeq]];
    true
};

if (_action == "load") exitWith {
    uiNamespace setVariable ["aarma_rec_feedback", _arguments];
    ctrlSetFocus (_arguments displayCtrl 101);
};

if (_action == "submit") exitWith {
    private _text = ctrlText (_arguments displayCtrl 101);
    (_arguments getVariable ["aarma_rec_feedback_screenshot", ["", ""]]) params ["_recording", "_screenshotSeq"];
    _arguments closeDisplay 1;
    if (_text == "") exitWith {};
    _text = [_text, AARMA_REC_MAX_TEXT_CHARS] call (uiNamespace getVariable "aarma_fnc_recordCut");
    private _watched = diag_tickTime < (uiNamespace getVariable ["aarma_watch_until_tick_s", -1]);
    private _fields = [
        [AARMA_REC_FIELD_SIM_S, missionNamespace getVariable ["aarma_rec_feedback_sim_s", time toFixed 3]],
        [AARMA_REC_FIELD_TEXT, _text],
        [AARMA_REC_FIELD_WATCHED, str _watched]
    ];
    if (_screenshotSeq != "" && {_recording == (uiNamespace getVariable ["aarma_rec_id", ""])}) then {
        _fields pushBack [AARMA_REC_FIELD_SCREENSHOT_SEQ, _screenshotSeq];
    };
    [AARMA_REC_KIND_FEEDBACK, _fields] call (uiNamespace getVariable "aarma_fnc_recordEvent");
    // Shown back with the mission clock, so the player sees it was taken
    // and when, and whether a request reaches anyone now. The reader knows
    // this line by its words and leaves it out.
    private _echo = AARMA_REC_ECHO_NOTE;
    if (((_text trim [toString [32, 9], 1]) select [0, 1]) == AARMA_REC_REQUEST_PREFIX) then {
        _echo = [AARMA_REC_ECHO_REQUEST_UNWATCHED, AARMA_REC_ECHO_REQUEST_SENT] select _watched;
    };
    private _seconds = floor (missionNamespace getVariable ["aarma_rec_feedback_clock", time]);
    private _captureStatus = ["", " (screenshot unavailable)"] select (_recording != "" && {_screenshotSeq == ""});
    systemChat format ["[%1:%2%3] %4%5%6", floor (_seconds / 60), ["", "0"] select (_seconds % 60 < 10), _seconds % 60,
        _echo, _text, _captureStatus];
};
