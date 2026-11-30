// A house to hold, 80 m north of the player. On a real map, take houses
// that are already there: nearestObjects [position, ["House"], radius]
// lists them, and garrison.sqf skips one with no positions.
garrisonHouse = createVehicle ["Land_i_House_Small_01_V1_F", player getPos [80, 0], [], 0, "CAN_COLLIDE"];

// Four enemies next to it, who move in after five seconds of mission time.
// They are in combat and walking away, the case where a group's followers
// have planned paths to their formation places when they are moved.
garrisonGroup = createGroup [east, true];
for "_i" from 1 to 4 do {
    garrisonGroup createUnit ["O_Soldier_F", garrisonHouse getPos [15, 180], [], 3, "NONE"];
};
garrisonGroup setBehaviourStrong "COMBAT";
garrisonGroup move (garrisonHouse getPos [60, 180]);
[] spawn {
    sleep 5;
    garrisoned = [garrisonGroup, garrisonHouse] call compile preprocessFileLineNumbers "garrison.sqf";
};
