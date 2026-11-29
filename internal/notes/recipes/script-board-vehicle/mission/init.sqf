// A truck 20 m east of the player and two soldiers in the player's group.
// In a mission these are a vehicle and units you placed.
boardTruck = createVehicle ["B_Truck_01_transport_F", player getPos [20, 90], [], 0, "NONE"];
boardSquad = [];
for "_i" from 1 to 2 do {
    boardSquad pushBack ((group player) createUnit ["B_Soldier_F", player getPos [15, 180], [], 2, "NONE"]);
};

// Each time the player gets into the truck, the squad gets into its cargo
// seats, and each time the player gets out, so does the squad. With the
// player leading, ordering the squad in with orderGetIn moved nobody; the
// GetInCargo and GetOut actions do. Arguments of action: the action's
// name, then the vehicle.
[] spawn {
    while { true } do {
        waitUntil { sleep 0.5; vehicle player isEqualTo boardTruck };
        { _x action ["GetInCargo", boardTruck] } forEach boardSquad;
        waitUntil { sleep 0.5; vehicle player isNotEqualTo boardTruck };
        { _x action ["GetOut", boardTruck] } forEach boardSquad;
    };
};
