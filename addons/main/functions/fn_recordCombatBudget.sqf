#include "..\recording.hpp"

params [["_kind", ""], ["_important", false], ["_limit", 0], ["_flush", false]];
private _budget = missionNamespace getVariable ["aarma_rec_combat", []];
if (_budget isEqualTo []) exitWith {nil};

_budget params ["_secondS", "_counts", "_omitted", "_batches"];
private _nowS = floor time;
if (_flush || {_nowS != _secondS}) then {
    private _record = uiNamespace getVariable "aarma_fnc_recordEvent";
    {
        private _rows = _batches getOrDefault [_x, []];
        if (_rows isNotEqualTo []) then {
            [_x, [[AARMA_REC_FIELD_ROWS, _rows]]] call _record;
        };
    } forEach [AARMA_REC_KIND_SHOT, AARMA_REC_KIND_IMPACT, AARMA_REC_KIND_HIT, AARMA_REC_KIND_SUPPRESSION];
    if (count _omitted > 0) then {
        [AARMA_REC_KIND_CAPTURE_LIMIT, [
            [AARMA_REC_FIELD_SIM_S, _secondS toFixed 0],
            [AARMA_REC_FIELD_ROWS, (keys _omitted) apply {[_x, (_omitted get _x) toFixed 0]}]
        ]] call _record;
    };
    if (_nowS != _secondS) then {
        _budget set [0, _nowS];
        _budget set [1, createHashMap];
        _counts = _budget # 1;
    };
    _budget set [2, createHashMap];
    _budget set [3, createHashMap];
    _omitted = _budget # 2;
    _batches = _budget # 3;
};
if (_kind == "") exitWith {nil};

private _key = _kind + (["", "_important"] select _important);
private _count = _counts getOrDefault [_key, 0];
if (_count >= _limit) exitWith {
    _omitted set [_kind, (_omitted getOrDefault [_kind, 0]) + 1];
    nil
};
_counts set [_key, _count + 1];
_batches getOrDefaultCall [_kind, {[]}, true]
