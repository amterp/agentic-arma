// Two guards 60 m north of the player, on the player's side so nobody
// shoots. In a mission these are units you placed or spawned.
private _group = createGroup [west, true];
guards = [];
{
    guards pushBack (_group createUnit ["B_Soldier_F", player getPos [60, _x], [], 0, "NONE"]);
} forEach [350, 10];

// React once when every guard is dead.
[] spawn {
    waitUntil { sleep 1; guards findIf { alive _x } == -1 };
    guardsDead = true;
};

// React once when the player is within 25 m of a place.
checkpointPosition = player getPos [300, 90];
[] spawn {
    waitUntil { sleep 1; player distance2D checkpointPosition < 25 };
    checkpointReached = true;
};
