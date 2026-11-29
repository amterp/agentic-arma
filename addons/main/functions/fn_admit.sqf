#include "..\protocol.hpp"

// Checks a request after the hello against the state it was written for.
// Returns true when it may act. Otherwise it has replied with the reason.
params ["_ticket", "_connection", "_mode", "_request", "_response", "_modes"];

private _hello = uiNamespace getVariable ["aarma_hello", []];
uiNamespace setVariable ["aarma_hello", []];
private _budgetMs = _request getOrDefault [AARMA_FIELD_REMAINING_MS, -1];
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
    if !(_mode in _modes) exitWith {AARMA_WRONG_MODE};
    private _state = call (uiNamespace getVariable "aarma_fnc_editorState");
    if ({ _x in _request && {(_request get _x) isNotEqualTo (_state get _x)} } count keys _state > 0) exitWith {AARMA_STATE_CHANGED};
    ""
};

if (_reject != "") exitWith {
    [_ticket, _response, _reject] call (uiNamespace getVariable "aarma_fnc_reject");
    false
};
true
