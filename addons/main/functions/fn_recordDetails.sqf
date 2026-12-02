#include "..\recording.hpp"

params ["_which", ["_groups", []]];
private _rows = uiNamespace getVariable "aarma_fnc_recordRows";
private _cut = uiNamespace getVariable "aarma_fnc_recordCut";

switch _which do {
    case "view": {
        private _entity = uiNamespace getVariable "aarma_fnc_recordEntity";
        private _vehicle = vehicle player;
        private _cursor = cursorTarget;
        private _fields = [
            [AARMA_REC_FIELD_CAMERA_MODE, cameraView],
            [AARMA_REC_FIELD_CAMERA_POS_ASL_M, ((AGLToASL (positionCameraToWorld [0, 0, 0])) apply {_x toFixed 1}) joinString ","],
            [AARMA_REC_FIELD_VIEW_DIRECTION, ((getCameraViewDirection player) apply {_x toFixed 3}) joinString ","]
        ];
        if (!isNull _cursor && {_cursor isKindOf "AllVehicles"}) then {
            _fields pushBack [AARMA_REC_FIELD_CURSOR_ID, [_cursor] call _entity];
        };
        private _weapon = "";
        if (_vehicle isEqualTo player) then {
            _weapon = currentMuzzle player;
        } else {
            if (gunner _vehicle isEqualTo player) then {
                private _seats = (fullCrew _vehicle) select {(_x # 0) isEqualTo player};
                if (_seats isNotEqualTo []) then {
                    _weapon = (weaponState [_vehicle, (_seats # 0) # 3]) param [0, ""];
                };
            };
        };
        if (_weapon != "") then {
            _fields pushBack [AARMA_REC_FIELD_AIM_DIRECTION, ((_vehicle weaponDirection _weapon) apply {_x toFixed 3}) joinString ","];
        };
        if (_vehicle isNotEqualTo player) then {
            _fields pushBack [AARMA_REC_FIELD_VEHICLE_DAMAGE, damage _vehicle toFixed 2];
        };
        _fields
    };
    case "sounds": {
        private _ids = soundParams -1;
        private _root = toLower getMissionPath "";
        private _active = [];
        {
            private _file = (soundParams _x) param [0, ""];
            if (_root != "" && {toLower _file find _root == 0}) then {
                _active pushBack [_x toFixed 0, [_file select [count _root], AARMA_REC_MAX_NAME_CHARS] call _cut];
            };
        } forEach (_ids select [((count _ids) - 128) max 0, 128]);
        [AARMA_REC_KIND_SOUNDS, _active select [0, AARMA_REC_MAX_ROWS_PER_LINE], true,
            count _ids > 128 || {count _active > AARMA_REC_MAX_ROWS_PER_LINE}, true] call _rows;
    };
    case "markers": {
        private _markers = allMapMarkers;
        [AARMA_REC_KIND_MARKERS, (_markers select [0, 64]) apply {
            private _at = markerPos _x;
            [
                [_x, AARMA_REC_MAX_NAME_CHARS] call _cut,
                [markerText _x, AARMA_REC_MAX_NAME_CHARS] call _cut,
                markerShape _x, markerType _x, markerColor _x, markerAlpha _x toFixed 2,
                (_at # 0) toFixed 1, (_at # 1) toFixed 1
            ]
        }, true, count _markers > 64, true] call _rows;
    };
    case "groups": {
        private _entity = uiNamespace getVariable "aarma_fnc_recordEntity";
        [AARMA_REC_KIND_GROUP_ORDERS, (_groups select [0, AARMA_REC_MAX_ROWS_PER_LINE]) apply {
            private _leader = leader _x;
            private _index = currentWaypoint _x;
            private _waypoint = [_x, _index];
            private _hasWaypoint = _index >= 0 && {_index < count waypoints _x};
            private _pos = if (isNull _leader) then {["", "", ""]} else {(getPosASL _leader) apply {_x toFixed 1}};
            private _dest = if (_hasWaypoint) then {(AGLToASL waypointPosition _waypoint) apply {_x toFixed 1}} else {["", "", ""]};
            [[_x] call _entity, [_leader] call _entity] + _pos + [
                currentCommand _leader, if (_hasWaypoint) then {waypointType _waypoint} else {""}
            ] + _dest
        }, false, count _groups > AARMA_REC_MAX_ROWS_PER_LINE, true] call _rows;
    };
};
