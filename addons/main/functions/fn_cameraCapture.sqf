#include "..\protocol.hpp"

params [["_cancel", false]];
private _shot = uiNamespace getVariable ["aarma_camera_capture", createHashMap];
if (count _shot == 0) exitWith {};

private _camera = _shot get "camera";
private _display = _shot get "display";
private _sameScene = !isNull _display && {findDisplay 46 isEqualTo _display} &&
    {(_shot get "generation") isEqualTo (uiNamespace getVariable "aarma_generation")} &&
    {(_shot get "mode") isEqualTo (call (uiNamespace getVariable "aarma_fnc_mode"))};
private _primary = [];
{
    if (_x select 2) exitWith { _primary = _x; };
} forEach allCameras;
private _ownsSubject = !isNull _camera && {cameraOn isEqualTo _camera};
private _finish = {
    params ["_message"];
    if (!isNull _camera) then {
        if (_sameScene && {_ownsSubject}) then {
            // Keep a new scripted effect on screen and restore the gameplay view underneath it.
            vehicle player switchCamera (_shot get "view");
        };
        camDestroy _camera;
    };
    uiNamespace setVariable ["aarma_camera_capture", nil];
    private _ticket = _shot get "ticket";
    private _response = _shot get "response";
    private _accepted = _shot get "accepted";
    if (_message != "" && {(_shot get "switch_at_s") < 0}) exitWith {
        [_ticket, _response, _message] call (uiNamespace getVariable "aarma_fnc_reject");
    };
    if (_message != "" && {!_accepted}) then {
        _response set [AARMA_FIELD_MESSAGE, _message];
    };
    _response set [AARMA_FIELD_ACCEPTED, _accepted];
    _response set [AARMA_FIELD_PROFILE_NAME, profileName];
    [_ticket, _response] call (uiNamespace getVariable "aarma_fnc_complete");
};
if (_cancel || {!_sameScene}) exitWith {
    [AARMA_CAMERA_SCENE_CHANGED] call _finish;
};

private _now_s = diag_tickTime;
if (_now_s >= _shot get "deadline_s") exitWith {
    ["screenshot deadline elapsed"] call _finish;
};
if (isGamePaused || {!alive player} || {dialog} || {visibleMap} || {!isNull findDisplay 49}) exitWith {
    [AARMA_CAMERA_VIEW_UNAVAILABLE] call _finish;
};
private _cameraFrame = _shot get "camera_frame";
if (_cameraFrame > 0) exitWith {
    if (!_ownsSubject || {(_primary param [0, objNull]) isNotEqualTo _camera}) exitWith {
        [AARMA_CAMERA_VIEW_UNAVAILABLE] call _finish;
    };
    if (_cameraFrame == 1) then {
        _shot set ["camera_frame", 2];
        _shot set ["accepted", screenshot (_shot get "file")];
    } else {
        [""] call _finish;
    };
};

if (cameraOn isNotEqualTo vehicle player || {!(cameraView in ["INTERNAL", "EXTERNAL"])} ||
    {(_primary param [3, "unknown"]) != ""}) exitWith {
    [AARMA_CAMERA_VIEW_UNAVAILABLE] call _finish;
};
private _switchAt_s = _shot get "switch_at_s";
if (_switchAt_s < 0) exitWith {
    _switchAt_s = _now_s + AARMA_CAMERA_WARNING_MS / 1000;
    if (_switchAt_s >= _shot get "deadline_s") exitWith {
        [AARMA_CAMERA_WARNING_DEADLINE] call _finish;
    };
    _shot set ["switch_at_s", _switchAt_s];
    systemChat "Agent screenshot in 1 second. Your view will briefly switch.";
};
if (_now_s < _switchAt_s) exitWith {};
private _position = _shot get "position";
private _direction = vectorNormalized ((_shot get "aim") vectorDiff _position);
if (_direction isEqualTo [0, 0, 0] || {_direction findIf {!finite _x} != -1}) exitWith {
    [AARMA_INVALID_ARGUMENTS] call _finish;
};
private _right = vectorNormalized (_direction vectorCrossProduct [0, 0, 1]);
if (_right isEqualTo [0, 0, 0]) then {
    _right = [1, 0, 0];
};
if !([_shot get "ticket"] call (uiNamespace getVariable "aarma_fnc_claim")) exitWith {
    uiNamespace setVariable ["aarma_camera_capture", nil];
};

_shot set ["camera_frame", 1];
_camera = "camera" camCreate (ASLToAGL _position);
_shot set ["camera", _camera];
if (isNull _camera) exitWith {
    ["the game could not create the screenshot camera"] call _finish;
};
_camera setVectorDirAndUp [_direction, _right vectorCrossProduct _direction];
_shot set ["view", cameraView];
// A full-screen cameraEffect would replace any mission render-to-texture feeds.
_camera switchCamera "INTERNAL";
