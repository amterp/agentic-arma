#include "..\protocol.hpp"

params ["_ticket", "_connection", "_mode", "_request", "_response"];

private _hello = uiNamespace getVariable ["aarma_hello", []];
uiNamespace setVariable ["aarma_hello", []];
private _budgetMs = _request getOrDefault [AARMA_FIELD_REMAINING_MS, -1];
private _script = _request getOrDefault [AARMA_FIELD_SCRIPT, ""];
private _process = uiNamespace getVariable "aarma_process";
private _generation = (uiNamespace getVariable "aarma_generation") toFixed 0;

private _game = _request getOrDefault [AARMA_FIELD_GAME_GENERATION, ""];
private _session = _request getOrDefault [AARMA_FIELD_EDITOR_GENERATION, ""];
private _reject = call {
    if (count _hello != 4 || {(_hello select [0, 3]) isNotEqualTo [_response get AARMA_FIELD_ID, _connection, _mode]}) exitWith {
        "request requires a fresh hello on this connection"
    };
    if (isNil "_game" || {isNil "_session"} || {_game isNotEqualTo _process} || {_session isNotEqualTo _generation}) exitWith {
        "game or editor generation changed"
    };
    private _sample_s = _hello select 3;
    private _now_s = diag_tickTime;
    private _elapsed_s = _now_s - _sample_s;
    // Cover the timer resolution and the rounding of both SQF samples.
    private _margin_s = 0.016 + (abs _sample_s + abs _now_s) / 16777216;
    if (isNil "_budgetMs" || {!(_budgetMs isEqualType 0)} || {_budgetMs < 1} || {_budgetMs > AARMA_MAX_TIMEOUT_MS} ||
        {_budgetMs != floor _budgetMs} || {_elapsed_s < 0} || {_elapsed_s + _margin_s >= _budgetMs / 1000}) exitWith {
        "request deadline elapsed or invalid"
    };
    if (isNil "_script" || {!(_script isEqualType "")} || {_script == ""} || {_mode != call (uiNamespace getVariable "aarma_fnc_mode")}) exitWith {
        "invalid script or unsupported game state"
    };
    ""
};

if (_reject != "") exitWith {
    _response set [AARMA_FIELD_OUTCOME, AARMA_REJECTED];
    _response set [AARMA_FIELD_MESSAGE, _reject];
    [_ticket, _response] call (uiNamespace getVariable "aarma_fnc_reply");
};

private _claim = "aarma" callExtension ["claim", [_ticket]];
if ((_claim select 1) != 0 || {(_claim select 2) != 0}) exitWith {};

private _result = [] call compile _script;
private _type = "nil";
if (!isNil "_result") then {
    _type = typeName _result;
    private _text = str _result;
    if (_result isEqualType 0 && {finite _result} && {_result == floor _result}) then {
        _text = _result toFixed 0;
    };
    _response set [AARMA_FIELD_VALUE, _text];
};

_response set [AARMA_FIELD_OUTCOME, AARMA_COMPLETED];
_response set [AARMA_FIELD_SQF_TYPE, _type];
_response set [AARMA_FIELD_SCRIPT_ERRORS, AARMA_UNAVAILABLE];
[_ticket, _response] call (uiNamespace getVariable "aarma_fnc_reply");
