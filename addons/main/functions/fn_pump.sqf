#include "..\protocol.hpp"

private _mode = call (uiNamespace getVariable "aarma_fnc_mode");
if (_mode == "") exitWith {
    [] call (uiNamespace getVariable "aarma_fnc_suspend");
};

if (_mode != uiNamespace getVariable ["aarma_mode", ""]) then {
    [true] call (uiNamespace getVariable "aarma_fnc_cameraCapture");
    uiNamespace setVariable ["aarma_hello", []];
    uiNamespace setVariable ["aarma_partial", []];
    uiNamespace setVariable ["aarma_mode", _mode];
    uiNamespace setVariable ["aarma_generation", (uiNamespace getVariable "aarma_generation") + 1];
};
if (_mode == AARMA_MODE_PREVIEW || {_mode == AARMA_MODE_SINGLE_PLAYER}) then {
    uiNamespace setVariable ["aarma_debriefAllowed", true];
};

if (_mode == AARMA_MODE_EDEN && {diag_tickTime < uiNamespace getVariable ["aarma_camera_restore_until_s", -1]}) then {
    ["restore"] call (uiNamespace getVariable "aarma_fnc_editorCamera");
};

if (uiNamespace getVariable "aarma_generation" >= 16777216) exitWith {
    [] call (uiNamespace getVariable "aarma_fnc_suspend");
};

if (uiNamespace getVariable ["aarma_process", ""] == "" && {diag_tickTime >= uiNamespace getVariable ["aarma_nextStart_s", 0]}) then {
    private _start = "aarma" callExtension ["start", []];
    if ((_start select 1) == 0 && {(_start select 2) == 0}) then {
        uiNamespace setVariable ["aarma_process", _start select 0];
    } else {
        uiNamespace setVariable ["aarma_nextStart_s", diag_tickTime + 1];
    };
};
if (uiNamespace getVariable ["aarma_process", ""] == "") exitWith {};

if (count (uiNamespace getVariable ["aarma_execution", createHashMap]) > 0) exitWith {};

for "_chunkIndex" from 1 to 4 do {
    if (!isNil {uiNamespace getVariable "aarma_camera_capture"}) exitWith {};
    // A request handled on the frame of a preview start could edit the
    // mission or start a preview before Eden announces the one that was
    // asked for. Checked before every poll: the start may have been
    // dispatched by this same loop.
    if (diag_frameNo isEqualTo (uiNamespace getVariable ["aarma_preview_start_frame", -1])) exitWith {};
    private _reply = "aarma" callExtension ["poll", []];
    private _chunk = _reply select 0;
    if (_chunk == "" || {(_reply select 1) != 0} || {(_reply select 2) != 0}) exitWith {};

    private _ticketEnd = _chunk find ":";
    private _ticket = _chunk select [0, _ticketEnd];
    private _rest = _chunk select [_ticketEnd + 1];
    private _connectionEnd = _rest find ":";
    private _connection = _rest select [0, _connectionEnd];
    private _flags = _rest select [_connectionEnd + 1, 2];
    private _piece = _rest select [_connectionEnd + 4];

    if ((_flags select [0, 1]) == "1") then {
        uiNamespace setVariable ["aarma_partial", [_ticket, _connection, ""]];
    };
    private _partial = uiNamespace getVariable ["aarma_partial", []];
    if (count _partial == 3 && {(_partial select 0) == _ticket} && {(_partial select 1) == _connection}) then {
        private _body = (_partial select 2) + _piece;
        if (count _body > AARMA_MAX_BODY_BYTES) exitWith {
            uiNamespace setVariable ["aarma_partial", []];
        };
        if ((_flags select [1, 1]) == "1") then {
            uiNamespace setVariable ["aarma_partial", []];
            [_ticket, _connection, _mode, _body] call (uiNamespace getVariable "aarma_fnc_dispatch");
        } else {
            _partial set [2, _body];
        };
    };
};
