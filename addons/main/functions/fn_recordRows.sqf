#include "..\recording.hpp"

// Writes a snapshot as rows of text cells, at most a hundred rows a line so
// no line passes the extension's limit. With _whenChanged, a snapshot equal
// to the last one of its kind is skipped: that is the recorder's only
// comparison, and what a change means is worked out by the reader.
params ["_kind", "_rows", "_whenChanged", "_wasCut", ["_emitEmpty", false]];
private _last = missionNamespace getVariable "aarma_rec_last";
private _text = if (_whenChanged) then {str [_rows, _wasCut]} else {""};
if (_whenChanged && {(_last getOrDefault [_kind, ""]) isEqualTo _text}) exitWith {};
if (_whenChanged) then {_last set [_kind, _text]};
private _simS = time toFixed 3;
if (_emitEmpty && {_rows isEqualTo []}) exitWith {
    [_kind, [
        [AARMA_REC_FIELD_SIM_S, _simS],
        [AARMA_REC_FIELD_ROWS, []],
        [AARMA_REC_FIELD_ROWS_CUT, str _wasCut]
    ]] call (uiNamespace getVariable "aarma_fnc_recordEvent");
};
for "_from" from 0 to (count _rows - 1) step AARMA_REC_MAX_ROWS_PER_LINE do {
    private _fields = [
        [AARMA_REC_FIELD_SIM_S, _simS],
        [AARMA_REC_FIELD_ROWS, _rows select [_from, AARMA_REC_MAX_ROWS_PER_LINE]]
    ];
    if (_wasCut) then {
        _fields pushBack [AARMA_REC_FIELD_ROWS_CUT, "true"];
    };
    [_kind, _fields] call (uiNamespace getVariable "aarma_fnc_recordEvent");
};
