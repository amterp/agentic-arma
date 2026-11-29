// Counts Eden's own events, so the bridge can say whether the editor holds
// what the mission file holds. Called with the event's kind.
params ["_kind"];
private _count = { uiNamespace setVariable [_this, (uiNamespace getVariable [_this, 0]) + 1] };
private _changes = (uiNamespace getVariable ["aarma_changes", 0]) - (uiNamespace getVariable ["aarma_preview_changes", 0]);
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
    };
    case "load": {
        "aarma_loads" call _count;
        uiNamespace setVariable ["aarma_clean", _changes];
        uiNamespace setVariable ["aarma_preview_candidate", ""];
    };
    case "save": { "aarma_saves" call _count; uiNamespace setVariable ["aarma_clean", _changes] };
    // Starting a preview raises a history change of its own. Whatever was
    // counted between these two events is the preview's, not an edit.
    case "before_preview": {
        uiNamespace setVariable ["aarma_before_preview", uiNamespace getVariable ["aarma_changes", 0]];
        // Every announcement replaces the last, so one nobody asked the
        // bridge for erases a request whose preview never came.
        uiNamespace setVariable ["aarma_preview_candidate", uiNamespace getVariable ["aarma_preview_calling", ""]];
    };
    case "preview": {
        "aarma_previews" call _count;
        private _total = uiNamespace getVariable ["aarma_changes", 0];
        private _during = _total - (uiNamespace getVariable ["aarma_before_preview", _total]);
        uiNamespace setVariable ["aarma_preview_changes", (uiNamespace getVariable ["aarma_preview_changes", 0]) + _during];
        uiNamespace setVariable ["aarma_before_preview", nil];
        uiNamespace setVariable ["aarma_in_preview", true];
        uiNamespace setVariable ["aarma_preview_origin", uiNamespace getVariable ["aarma_preview_candidate", ""]];
        uiNamespace setVariable ["aarma_preview_candidate", ""];
    };
};
