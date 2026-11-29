// Plays two lines from dialogue\m01.bikb, the conversation file
// `aarma voice build` writes beside the lines' sounds. kbWasSaid turns true
// when a line has finished, so the script waits on it before the next line.
dlg_events = [];
[] spawn {
    // In a mission of your own the speaker is usually a unit placed in Eden.
    private _hq = (createGroup west) createUnit ["B_Soldier_F", player getPos [20, 0], [], 0, "NONE"];
    _hq kbAddTopic ["m01", "dialogue\m01.bikb"];
    player kbAddTopic ["m01", "dialogue\m01.bikb"];
    sleep 5;
    _hq kbTell [player, "m01", "order_move", true];
    dlg_events pushBack ["order_move", time];
    waitUntil { _hq kbWasSaid [player, "m01", "order_move", 3] };
    dlg_events pushBack ["order_move finished", time];
    player kbTell [_hq, "m01", "reply", true];
    dlg_events pushBack ["reply", time];
    waitUntil { player kbWasSaid [_hq, "m01", "reply", 3] };
    dlg_events pushBack ["reply finished", time];
};
