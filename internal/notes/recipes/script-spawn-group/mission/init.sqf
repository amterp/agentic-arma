// An enemy patrol far enough from the player that neither sees the other.
private _start = player getPos [1500, 0];
patrolDestination = _start getPos [200, 90];

// Arguments of createGroup: the side, then true to delete the group once
// it is empty. Arguments of createUnit: class, position, markers (none),
// placement radius in meters, special placement.
patrol = createGroup [east, true];
for "_i" from 1 to 3 do {
    patrol createUnit ["O_Soldier_F", _start, [], 5, "NONE"];
};

// Arguments of addWaypoint: where, and a radius in meters to scatter it.
private _waypoint = patrol addWaypoint [patrolDestination, 0];
_waypoint setWaypointType "MOVE";
_waypoint setWaypointSpeed "FULL";
