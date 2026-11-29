// Keeps the editor camera's saved form the same across a preview.
// A preview leaves the camera's direction changed by float noise of about
// 1e-7, and the mission file stores the camera, so the next save would
// differ with nothing edited. Called with "keep" before a preview,
// "restore" on each frame shortly after one ends, and "settle" before a
// save through the bridge. The editor sets the camera a few frames after
// its preview-end event, so a restore inside that event does not hold;
// one on the frames after it does, which covers a save from Eden's own
// menu. A save retires the kept camera, so a later small turn by the user
// is never undone.
params ["_action"];
private _camera = get3DENCamera;
if (isNull _camera) exitWith {};
// A camera that stands where the kept one stood and looks the same way to
// within the noise is that camera. One the user has turned or moved is not.
private _kept = uiNamespace getVariable ["aarma_camera", []];
private _isKept = count _kept == 3 && {(getPosASL _camera) isEqualTo (_kept select 0)} &&
    {(vectorDir _camera) vectorDistance (_kept select 1) < 0.0001} &&
    {(vectorUp _camera) vectorDistance (_kept select 2) < 0.0001};
if (_action == "keep") exitWith {
    // Several previews with no save between them keep the first one's.
    if (!_isKept) then {
        uiNamespace setVariable ["aarma_camera", [getPosASL _camera, vectorDir _camera, vectorUp _camera]];
    };
};
if (_isKept) exitWith {
    if !((vectorDir _camera) isEqualTo (_kept select 1) && {(vectorUp _camera) isEqualTo (_kept select 2)}) then {
        _camera setVectorDirAndUp [_kept select 1, _kept select 2];
    };
};
if (_action == "restore") exitWith {};
// The engine brings direction vectors to unit length when they are set,
// and a camera loaded from a file may not have been through that yet.
_camera setVectorDirAndUp [vectorDir _camera, vectorUp _camera];
