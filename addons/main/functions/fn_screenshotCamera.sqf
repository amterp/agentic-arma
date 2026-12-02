#include "..\protocol.hpp"

params ["_ticket", "", "_mode", "_request", "_response"];
private _hello = uiNamespace getVariable ["aarma_hello", []];
if !(_this call (uiNamespace getVariable "aarma_fnc_admit")) exitWith {};

private _file = _request getOrDefault [AARMA_FIELD_FILE_NAME, ""];
private _position = _request getOrDefault [AARMA_FIELD_CAMERA_POSITION_ASL_M, []];
private _aim = _request getOrDefault [AARMA_FIELD_AIM_AT_ASL_M, []];
private _isPoint = {
    _this isEqualType [] && {count _this == 3} && {_this isEqualTypeAll 0} &&
        {_this findIf {!finite _x} == -1}
};
if (isNil "_file" || {!(_file isEqualType "")} || {_file == ""} ||
    {isNil "_position"} || {isNil "_aim"} || {!(_position call _isPoint)} ||
    {!(_aim call _isPoint)} || {_position isEqualTo _aim}) exitWith {
    [_ticket, _response, AARMA_INVALID_ARGUMENTS] call (uiNamespace getVariable "aarma_fnc_reject");
};
private _deadline_s = (_hello select 3) + (_request get AARMA_FIELD_REMAINING_MS) / 1000;
uiNamespace setVariable ["aarma_camera_capture", createHashMapFromArray [
    ["ticket", _ticket], ["response", _response], ["file", _file],
    ["position", _position], ["aim", _aim], ["mode", _mode],
    ["generation", uiNamespace getVariable "aarma_generation"], ["display", findDisplay 46],
    ["deadline_s", _deadline_s], ["switch_at_s", -1], ["camera_frame", 0],
    ["camera", objNull], ["accepted", false]
]];
