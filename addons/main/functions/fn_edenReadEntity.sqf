#include "..\protocol.hpp"

params ["_entity", "_id", "_kind"];

private _name = (_entity get3DENAttribute "name") param [0, "", [""]];
private _className = "";
private _groupID = -1;
private _index = -1;
private _position = (_entity get3DENAttribute "position") param [0, [], [[]]];
switch (_kind) do {
    case "object";
    case "trigger";
    case "logic": {
        _className = typeOf _entity;
        if (_kind == "object") then {
            _groupID = get3DENEntityID (group _entity);
        };
    };
    case "group": {
        _position = [];
    };
    case "marker": {
        _name = _entity;
        _className = (_entity get3DENAttribute "itemClass") param [0, "", [""]];
        // Eden holds a marker's height above sea level.
        if (count _position == 3) then {
            _position = ASLToATL _position;
        };
    };
    case "waypoint": {
        _className = (_entity get3DENAttribute "itemClass") param [0, "", [""]];
        _groupID = get3DENEntityID (_entity select 0);
        _index = _entity select 1;
    };
    case "comment": {
        if (count _position == 3) then {
            _position = ASLToATL _position;
        };
    };
};
private _positionValue = ["nil"];
if (count _position == 3) then {
    _positionValue = [_position] call (uiNamespace getVariable "aarma_fnc_value");
};
createHashMapFromArray [
    [AARMA_FIELD_ENTITY_ID, _id toFixed 0],
    [AARMA_FIELD_KIND, _kind],
    [AARMA_FIELD_LAYER_ID, (get3DENLayer _entity) toFixed 0],
    [AARMA_FIELD_NAME, _name],
    [AARMA_FIELD_CLASS_NAME, _className],
    [AARMA_FIELD_POSITION_ATL_M, _positionValue],
    [AARMA_FIELD_GROUP_ID, _groupID toFixed 0],
    [AARMA_FIELD_INDEX, _index toFixed 0]
]
