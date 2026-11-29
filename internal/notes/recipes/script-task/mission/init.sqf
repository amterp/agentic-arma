// Arguments: who gets the task, the task's ID, [description, title, marker],
// where it points (objNull for nowhere), its first state, its priority,
// whether to show the notification.
[player, "taskReachBridge", ["Get to the bridge before the convoy does.", "Reach the bridge", ""], objNull, "ASSIGNED", 1, true] call BIS_fnc_taskCreate;
[player, "taskKeepTruck", ["The supply truck must survive.", "Protect the truck", ""], objNull, "CREATED", 0, false] call BIS_fnc_taskCreate;

// Change a task when the mission decides its outcome. Each block waits for
// a variable the rest of the mission sets. Arguments: the task's ID, the new
// state, whether to show the notification.
[] spawn {
    waitUntil { sleep 1; missionNamespace getVariable ["bridgeReached", false] };
    ["taskReachBridge", "SUCCEEDED", true] call BIS_fnc_taskSetState;
};
[] spawn {
    waitUntil { sleep 1; missionNamespace getVariable ["truckLost", false] };
    ["taskKeepTruck", "FAILED", true] call BIS_fnc_taskSetState;
};
