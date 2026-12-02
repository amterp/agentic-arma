#include "..\protocol.hpp"

params ["_ticket", "", "", "_request", "_response"];
if !(_this call (uiNamespace getVariable "aarma_fnc_admit")) exitWith {};

private _path = _request getOrDefault [AARMA_FIELD_PATH, 0];
private _music = (_request get AARMA_FIELD_OPERATION) == AARMA_OP_MUSIC_TRACKS;
private _fields = _request getOrDefault [AARMA_FIELD_FIELDS, 0];
private _after = _request getOrDefault [AARMA_FIELD_AFTER_INDEX, -2];
private _limit = _request getOrDefault [AARMA_FIELD_LIMIT, -1];
private _budgetMs = _request getOrDefault [AARMA_FIELD_BUDGET_MS, -1];
private _names = {
    params ["_list", "_min", "_max"];
    !isNil "_list" && {_list isEqualType []} && {count _list >= _min} && {count _list <= _max} &&
    // isEqualTypeAll is false for an empty array.
    {_list isEqualTo [] || {_list isEqualTypeAll ""}} && {_list findIf {_x == "" || {count _x > AARMA_MAX_CONFIG_NAME}} == -1}
};
private _whole = {
    params ["_number", "_min", "_max"];
    !isNil "_number" && {_number isEqualType 0} && {_number >= _min} && {_number <= _max} && {_number == floor _number}
};
if (!([_path, 1, AARMA_MAX_CONFIG_PATH] call _names) || {_music && {_path isNotEqualTo [AARMA_MUSIC_CONFIG_CLASS]}} ||
    {!([_fields, 0, AARMA_MAX_CONFIG_FIELDS] call _names)} ||
    {!([_after, -1, AARMA_MAX_EDEN_ID] call _whole)} || {!([_limit, 1, AARMA_MAX_CONFIG_PAGE] call _whole)} ||
    {!([_budgetMs, 1, AARMA_MAX_CONFIG_BUDGET_MS] call _whole)}) exitWith {
    [_ticket, _response, AARMA_INVALID_ARGUMENTS] call (uiNamespace getVariable "aarma_fnc_reject");
};
if !([_ticket] call (uiNamespace getVariable "aarma_fnc_claim")) exitWith {};

private _class = configFile;
{ _class = _class >> _x } forEach _path;
if !(isClass _class) exitWith {
    [_ticket, _response, AARMA_UNKNOWN_CONFIG_CLASS] call (uiNamespace getVariable "aarma_fnc_reject");
};

// Texts are cut by character, so a cut never splits one.
forceUnicode 0;
private _cut = false;
private _text = {
    params ["_value", "_max"];
    if (count _value > _max) then {
        _cut = true;
        _value = _value select [0, _max];
    };
    ["s", _value]
};
private _scalar = {
    params ["_value", "_max"];
    if (_value isEqualType "") exitWith {[_value, _max] call _text};
    if (_value isEqualType 0 && {finite _value}) exitWith {["n", _value toFixed 20]};
    _cut = true;
    ["nil"]
};
private _array = {
    params ["_items", "_max", "_nested"];
    if (count _items > _max) then {
        _cut = true;
        _items = _items select [0, _max];
    };
    ["a", _items apply {
        if (_x isEqualType [] && {_nested}) then {
            [_x, AARMA_MAX_CONFIG_NESTED, false] call _array
        } else {
            [_x, AARMA_MAX_CONFIG_NESTED_TEXT] call _scalar
        }
    }]
};

private _readValue = {
    params ["_entry", "_field"];
    if (_music && {_field isEqualTo AARMA_MUSIC_SOURCE_ADDONS_FIELD}) exitWith {
        [configSourceAddonList _entry, AARMA_MAX_CONFIG_ARRAY, false] call _array
    };
    if (_music && {_field isEqualTo AARMA_MUSIC_SOURCE_MOD_FIELD}) exitWith {
        [configSourceMod _entry, AARMA_MAX_CONFIG_TEXT] call _text
    };
    private _property = _entry >> _field;
    if (isText _property) exitWith {[getText _property, AARMA_MAX_CONFIG_TEXT] call _text};
    if (isNumber _property) exitWith {["n", (getNumber _property) toFixed 20]};
    if (isArray _property) exitWith {[getArray _property, AARMA_MAX_CONFIG_ARRAY, true] call _array};
    ["nil"]
};

private _count = count _class;
private _next = _after;
private _rows = [];
private _bytes = 0;
private _examined = 0;
private _start = diag_tickTime;
private _stop = false;
while {!_stop && {_next + 1 < _count}} do {
    private _entry = _class select (_next + 1);
    if (isClass _entry) then {
        if (count _rows >= _limit) then {
            _stop = true;
        } else {
            _cut = false;
            private _values = _fields apply {[_entry, _x] call _readValue};
            private _row = createHashMapFromArray [
                [AARMA_FIELD_INDEX, (_next + 1) toFixed 0], [AARMA_FIELD_CLASS_NAME, configName _entry],
                [AARMA_FIELD_PARENT, configName inheritsFrom _entry], [AARMA_FIELD_VALUES, _values], [AARMA_FIELD_CUT, _cut]
            ];
            forceUnicode -1;
            private _size = count toJSON _row;
            forceUnicode 0;
            // A row that does not fit opens the next page. The first row of a
            // page always fits, because the limits on a value bound a row.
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
