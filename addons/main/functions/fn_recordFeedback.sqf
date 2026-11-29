#include "..\recording.hpp"

// The player's feedback box. The engine's chat line does not open in single
// player, so the addon opens its own one-line box on the key the player has
// bound to Chat, and records what is submitted as a feedback event.
params ["_action", "_arguments"];

if (_action == "key") exitWith {
    // Read at each press, so a rebinding takes effect.
    if (inputAction "Chat" <= 0 && {!((_arguments select 1) in (actionKeys "Chat"))}) exitWith {false};
    if (!isNull (uiNamespace getVariable ["aarma_rec_feedback", displayNull])) exitWith {true};
    // The mission clock at the moment the player decided to speak.
    missionNamespace setVariable ["aarma_rec_feedback_sim_s", time toFixed 3];
    missionNamespace setVariable ["aarma_rec_feedback_clock", time];
    (_arguments select 0) createDisplay "aarma_feedback";
    true
};

if (_action == "load") exitWith {
    uiNamespace setVariable ["aarma_rec_feedback", _arguments];
    ctrlSetFocus (_arguments displayCtrl 101);
};

if (_action == "submit") exitWith {
    private _text = ctrlText (_arguments displayCtrl 101);
    _arguments closeDisplay 1;
    if (_text == "") exitWith {};
    _text = [_text, AARMA_REC_MAX_TEXT_CHARS] call (uiNamespace getVariable "aarma_fnc_recordCut");
    [AARMA_REC_KIND_FEEDBACK, [
        [AARMA_REC_FIELD_SIM_S, missionNamespace getVariable ["aarma_rec_feedback_sim_s", time toFixed 3]],
        [AARMA_REC_FIELD_TEXT, _text]
    ]] call (uiNamespace getVariable "aarma_fnc_recordEvent");
    // Shown back with the mission clock, so the player sees it was taken
    // and when. The reader knows this line by its words and leaves it out.
    private _seconds = floor (missionNamespace getVariable ["aarma_rec_feedback_clock", time]);
    systemChat format ["[%1:%2%3] %4%5", floor (_seconds / 60), ["", "0"] select (_seconds % 60 < 10), _seconds % 60,
        AARMA_REC_FEEDBACK_ECHO, _text];
};
