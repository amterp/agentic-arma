#include "..\recording.hpp"

// Writes one event: its kind, the mission clock and the fields given as
// [name, text] pairs. Every value is text, since the engine's JSON encoder
// rounds numbers. Before the recording is open the event is held.
params ["_kind", "_fields"];
private _state = missionNamespace getVariable ["aarma_rec_state", "off"];
if (_state == "off") exitWith {};
private _event = createHashMapFromArray _fields;
_event set ["k", _kind];
if !(AARMA_REC_FIELD_SIM_S in _event) then {
    _event set [AARMA_REC_FIELD_SIM_S, time toFixed 3];
};
if (_state == "held") exitWith {
    private _held = missionNamespace getVariable "aarma_rec_held";
    if (count _held < AARMA_REC_MAX_HELD_EVENTS) then {
        _held pushBack _event;
    };
};
"aarma" callExtension ["rec", [AARMA_REC_FORMAT, toJSON _event]];
