#include "..\protocol.hpp"

// The editor state a request can name in its expect fields, keyed by those
// fields' names.
private _changes = (uiNamespace getVariable ["aarma_changes", 0]) - (uiNamespace getVariable ["aarma_preview_changes", 0]);
createHashMapFromArray [
    [AARMA_FIELD_EXPECT_MISSION_DIR, getMissionPath ""],
    [AARMA_FIELD_EXPECT_LOAD_SERIAL, uiNamespace getVariable ["aarma_loads", 0]],
    [AARMA_FIELD_EXPECT_CHANGE_SERIAL, _changes],
    [AARMA_FIELD_EXPECT_SAVE_COUNT, uiNamespace getVariable ["aarma_saves", 0]]
]
