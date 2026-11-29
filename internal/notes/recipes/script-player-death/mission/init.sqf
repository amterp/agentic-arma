// The player's death does not end a mission, so fail it here. The argument
// is the CfgDebriefing class from description.ext.
player addEventHandler ["Killed", {
    playerDied = true;
    failMission "PlayerKilled";
}];
