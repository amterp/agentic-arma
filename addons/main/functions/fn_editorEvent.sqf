// Counts Eden's own events, so the bridge can say whether the editor holds
// what the mission file holds. Called with the event's kind.
params ["_kind"];
private _count = { uiNamespace setVariable [_this, (uiNamespace getVariable [_this, 0]) + 1] };
private _changes = (uiNamespace getVariable ["aarma_changes", 0]) - (uiNamespace getVariable ["aarma_preview_changes", 0]);
switch (_kind) do {
    case "change": { "aarma_changes" call _count };
    case "load": { "aarma_loads" call _count; uiNamespace setVariable ["aarma_clean", _changes] };
    case "save": { "aarma_saves" call _count; uiNamespace setVariable ["aarma_clean", _changes] };
    // Starting a preview raises a history change of its own. Whatever was
    // counted between these two events is the preview's, not an edit.
    case "before_preview": { uiNamespace setVariable ["aarma_before_preview", uiNamespace getVariable ["aarma_changes", 0]] };
    case "preview": {
        "aarma_previews" call _count;
        private _total = uiNamespace getVariable ["aarma_changes", 0];
        private _during = _total - (uiNamespace getVariable ["aarma_before_preview", _total]);
        uiNamespace setVariable ["aarma_preview_changes", (uiNamespace getVariable ["aarma_preview_changes", 0]) + _during];
        uiNamespace setVariable ["aarma_before_preview", nil];
    };
};
