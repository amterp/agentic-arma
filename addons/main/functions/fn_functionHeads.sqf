#include "..\protocol.hpp"

params ["_ticket", "", "", "_request", "_response"];
if !(_this call (uiNamespace getVariable "aarma_fnc_admit")) exitWith {};

private _prefix = _request getOrDefault [AARMA_FIELD_PREFIX, 0];
private _after = _request getOrDefault [AARMA_FIELD_AFTER_INDEX, -2];
private _limit = _request getOrDefault [AARMA_FIELD_LIMIT, -1];
private _budgetMs = _request getOrDefault [AARMA_FIELD_BUDGET_MS, -1];
private _headChars = _request getOrDefault [AARMA_FIELD_HEAD_CHARS, -1];
private _whole = {
    params ["_number", "_min", "_max"];
    !isNil "_number" && {_number isEqualType 0} && {_number >= _min} && {_number <= _max} && {_number == floor _number}
};
if (isNil "_prefix" || {!(_prefix isEqualType "")} || {count _prefix > AARMA_MAX_FUNCTION_PREFIX} ||
    {!([_after, -1, AARMA_MAX_EDEN_ID] call _whole)} || {!([_limit, 1, AARMA_MAX_FUNCTION_PAGE] call _whole)} ||
    {!([_budgetMs, 1, AARMA_MAX_CONFIG_BUDGET_MS] call _whole)} ||
    {!([_headChars, 1, AARMA_MAX_FUNCTION_HEAD_CHARS] call _whole)}) exitWith {
    [_ticket, _response, AARMA_INVALID_ARGUMENTS] call (uiNamespace getVariable "aarma_fnc_reject");
};
if !([_ticket] call (uiNamespace getVariable "aarma_fnc_claim")) exitWith {};

// The functions library keeps its list and each function's record as code
// that returns the value.
private _held = {
    params ["_name"];
    private _value = uiNamespace getVariable _name;
    if (!isNil "_value" && {_value isEqualType {}}) then { _value = call _value };
    if (isNil "_value") then {[]} else {_value}
};
private _names = ["BIS_functions_list"] call _held;
if !(_names isEqualType []) then { _names = [] };

// Paths and addon prefixes are compared in one spelling: lower case, parts
// joined by backslashes, no leading separator.
private _parts = {
    params ["_path"];
    (toLower _path) splitString "\/"
};

// Whether each loaded addon ships with the game: it is in no mod, or in a
// mod the engine marks official. Two addons can share a prefix, and one of
// them from elsewhere makes the prefix not the game's.
private _mods = getLoadedModsInfo;
private _shipped = createHashMap;
{
    _x params ["_addonPrefix", "", "", "_modIndex"];
    private _fromGame = _modIndex < 0 || {_modIndex < count _mods && {(_mods select _modIndex) select 3}};
    private _key = (([_addonPrefix] call _parts) joinString "\") + "\";
    _shipped set [_key, _fromGame && {_shipped getOrDefault [_key, true]}];
} forEach allAddonsInfo;

// The path to open for a function's file, or "" when it must not be read.
// A file is read only when it lies inside an addon and every addon it lies
// inside ships with the game. With file patching on, a loose file can
// stand in for an addon's, so nothing is read. The path returned starts at
// the root of the addons: a relative one is looked for in the open
// mission's folder first.
private _shippedFile = {
    params ["_path"];
    if (isFilePatchingEnabled || {".." in _path} || {":" in _path}) exitWith {""};
    private _names = [_path] call _parts;
    private _folder = "";
    private _inside = false;
    private _ours = true;
    {
        _folder = _folder + _x + "\";
        private _fromGame = _shipped get _folder;
        if (!isNil "_fromGame") then {
            _inside = true;
            _ours = _ours && {_fromGame};
        };
    } forEach (_names select [0, (count _names - 1) max 0]);
    if (_inside && {_ours}) then {"\" + (_names joinString "\")} else {""}
};

// Texts are counted and cut by character.
forceUnicode 0;
private _prefixChars = count _prefix;
private _wanted = toLower _prefix;
private _count = count _names;
private _next = _after;
private _rows = [];
private _bytes = 0;
private _examined = 0;
private _start = diag_tickTime;
private _stop = false;
while {!_stop && {_next + 1 < _count}} do {
    private _name = _names select (_next + 1);
    if (_name isEqualType "" && {_name != ""} && {toLower (_name select [0, _prefixChars]) == _wanted}) then {
        if (count _rows >= _limit) then {
            _stop = true;
        } else {
            private _record = [_name + "_meta"] call _held;
            private _path = "";
            if (_record isEqualType [] && {_record isNotEqualTo []} && {(_record select 0) isEqualType ""} &&
                {count (_record select 0) <= AARMA_MAX_FUNCTION_PATH}) then {
                _path = _record select 0;
            };
            private _file = if (_path == "") then {""} else {[_path] call _shippedFile};
            private _read = _file != "";
            private _head = "";
            private _sourceChars = 0;
            if (_read) then {
                private _source = loadFile _file;
                _sourceChars = count _source;
                _head = _source select [0, _headChars];
            };
            private _row = createHashMapFromArray [
                [AARMA_FIELD_INDEX, (_next + 1) toFixed 0], [AARMA_FIELD_NAME, _name], [AARMA_FIELD_PATH, _path],
                [AARMA_FIELD_READ, _read], [AARMA_FIELD_HEAD, _head], [AARMA_FIELD_SOURCE_CHARS, _sourceChars toFixed 0],
                [AARMA_FIELD_CUT, _sourceChars > _headChars]
            ];
            forceUnicode -1;
            private _size = count toJSON _row;
            forceUnicode 0;
            // A row that does not fit opens the next page.
            if (_rows isNotEqualTo [] && {_bytes + _size > AARMA_MAX_CONFIG_PAGE_BYTES}) then {
                _stop = true;
            } else {
                _rows pushBack _row;
                _bytes = _bytes + _size;
                _next = _next + 1;
            };
        };
    } else {
        _next = _next + 1;
    };
    _examined = _examined + 1;
    if (_examined >= AARMA_MAX_CONFIG_ENTRIES || {(diag_tickTime - _start) * 1000 >= _budgetMs}) then {
        _stop = true;
    };
};
forceUnicode -1;

_response set [AARMA_FIELD_ROWS, _rows];
_response set [AARMA_FIELD_NEXT_INDEX, _next toFixed 0];
_response set [AARMA_FIELD_ENTRY_COUNT, _count toFixed 0];
_response set [AARMA_FIELD_MORE, _next + 1 < _count];
[_ticket, _response] call (uiNamespace getVariable "aarma_fnc_complete");
