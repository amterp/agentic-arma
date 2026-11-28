#include "..\protocol.hpp"

params ["_aborted"];

private _execution = uiNamespace getVariable ["aarma_execution", createHashMap];
if (count _execution == 0) exitWith {};
uiNamespace setVariable ["aarma_execution", createHashMap];

private _response = _execution get "response";
private _errors = _execution get "errors";
private _truncated = _execution get "truncated";
private _signal = [AARMA_UNAVAILABLE, AARMA_NONE_OBSERVED] select (_execution get "errorHandler");
if (count _errors > 0 || {_truncated}) then {
    _signal = AARMA_OBSERVED;
};
_response set [AARMA_FIELD_SCRIPT_ERRORS, _signal];
_response set [AARMA_FIELD_ERRORS, _errors];
_response set [AARMA_FIELD_ERRORS_TRUNCATED, _truncated];

if (_aborted) then {
    _response set [AARMA_FIELD_OUTCOME, AARMA_ABORTED];
} else {
    _response set [AARMA_FIELD_OUTCOME, AARMA_COMPLETED];
    private _type = "nil";
    if (count _this > 1) then {
        private _value = _this select 1;
        _type = typeName _value;
        private _text = str _value;
        if (_value isEqualType 0 && {finite _value} && {_value == floor _value}) then {
            _text = _value toFixed 0;
        };
        _response set [AARMA_FIELD_VALUE, _text];
    };
    _response set [AARMA_FIELD_SQF_TYPE, _type];
};

[_execution get "ticket", _response] call (uiNamespace getVariable "aarma_fnc_reply");
