// Counts Eden's own events, so the bridge can say whether the editor holds
// what the mission file holds. Called with the event's kind.
params ["_kind"];
private _count = { uiNamespace setVariable [_this, (uiNamespace getVariable [_this, 0]) + 1] };
private _changes = (uiNamespace getVariable ["aarma_changes", 0]) - (uiNamespace getVariable ["aarma_preview_changes", 0]);
// Numbers are 32-bit floats: from 16777216 on, neighboring frames compare
// equal, so no frame number is taken as evidence.
private _frameIsExact = diag_frameNo < 16777216;
switch (_kind) do {
    case "change": { "aarma_changes" call _count };
    // Returning from a preview, Eden adds every entity again and reports a
    // new parent for each waypoint, on the frame the preview ends. Nobody
    // can edit during a preview, so those are not edits. A write through
    // the bridge on that frame still counts: it raises a history change.
    case "parent_change": {
        if (!(uiNamespace getVariable ["aarma_in_preview", false]) &&
            {diag_frameNo isNotEqualTo (uiNamespace getVariable ["aarma_preview_end_frame", -1])}) then {
            "aarma_changes" call _count;
        };
    };
    case "preview_end": {
        uiNamespace setVariable ["aarma_in_preview", false];
        uiNamespace setVariable ["aarma_preview_end_frame", diag_frameNo];
        // The editor was seen setting the camera 0.8 seconds after this
        // event and never later; the window leaves room for a slow frame.
        uiNamespace setVariable ["aarma_camera_restore_until_s", diag_tickTime + 3];
        [] call (uiNamespace getVariable "aarma_fnc_recordClose");
    };
    case "load": {
        "aarma_loads" call _count;
        uiNamespace setVariable ["aarma_clean", _changes];
        uiNamespace setVariable ["aarma_camera", nil];
        uiNamespace setVariable ["aarma_camera_restore_until_s", nil];
        uiNamespace setVariable ["aarma_preview_pending", []];
        uiNamespace setVariable ["aarma_preview_candidate", []];
    };
    case "save": {
        "aarma_saves" call _count;
        uiNamespace setVariable ["aarma_clean", _changes];
        uiNamespace setVariable ["aarma_camera", nil];
    };
    // Starting a preview raises a history change of its own. Whatever was
    // counted between these two events is the preview's, not an edit.
    case "before_preview": {
        ["keep"] call (uiNamespace getVariable "aarma_fnc_editorCamera");
        uiNamespace setVariable ["aarma_before_preview", uiNamespace getVariable ["aarma_changes", 0]];
        // Every announcement replaces the last and uses up the pending
        // start, so one nobody asked the bridge for names no request.
        private _pending = uiNamespace getVariable ["aarma_preview_pending", []];
        uiNamespace setVariable ["aarma_preview_pending", []];
        private _startRequestID = "";
        if (count _pending == 3 && {_frameIsExact} && {(_pending select 1) isEqualTo diag_frameNo} &&
            {(_pending select 2) isEqualTo (uiNamespace getVariable ["aarma_changes", 0])}) then {
            _startRequestID = _pending select 0;
        };
        uiNamespace setVariable ["aarma_preview_candidate", [_startRequestID, diag_frameNo]];
    };
    case "preview": {
        "aarma_previews" call _count;
        private _total = uiNamespace getVariable ["aarma_changes", 0];
        private _during = _total - (uiNamespace getVariable ["aarma_before_preview", _total]);
        uiNamespace setVariable ["aarma_preview_changes", (uiNamespace getVariable ["aarma_preview_changes", 0]) + _during];
        // Whether the editor holds a change no file holds, for the
        // recording of this preview. Compared after the preview's own
        // history change is set aside, as the editor's state is.
        uiNamespace setVariable ["aarma_preview_unsaved",
            (_total - (uiNamespace getVariable "aarma_preview_changes")) isNotEqualTo (uiNamespace getVariable ["aarma_clean", 0])];
        uiNamespace setVariable ["aarma_before_preview", nil];
        uiNamespace setVariable ["aarma_in_preview", true];
        // The frame counter stands still while a preview loads, so the
        // announcement of this preview was made on this frame.
        private _candidate = uiNamespace getVariable ["aarma_preview_candidate", []];
        private _startRequestID = "";
        if (count _candidate == 2 && {_frameIsExact} && {(_candidate select 1) isEqualTo diag_frameNo}) then {
            _startRequestID = _candidate select 0;
        };
        uiNamespace setVariable ["aarma_preview_origin", _startRequestID];
        uiNamespace setVariable ["aarma_preview_candidate", []];
    };
};
