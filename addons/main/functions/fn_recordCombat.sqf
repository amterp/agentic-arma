#include "..\recording.hpp"

#define COMBAT_RADIUS_M 450

params ["_kind", "_args", ["_mode", "direct"]];
if (missionNamespace getVariable ["aarma_rec_state", "off"] != "open" || {isNull player}) exitWith {};

private _entity = uiNamespace getVariable "aarma_fnc_recordEntity";
private _budget = uiNamespace getVariable "aarma_fnc_recordCombatBudget";
private _important = false;
switch _kind do {
    case AARMA_REC_KIND_SHOT: {
        _args params ["_projectile"];
        (getShotParents _projectile) params ["_source", "_instigator"];
        if (isNull _source && {isNull _instigator}) exitWith {};
        _important = _instigator isEqualTo player;
        if (!_important && {_source distance player > COMBAT_RADIUS_M}) exitWith {};
        private _batch = [_kind, _important, [12, 8] select _important] call _budget;
        if (isNil "_batch") exitWith {};
        private _next = (missionNamespace getVariable ["aarma_rec_next_shot", 0]) + 1;
        missionNamespace setVariable ["aarma_rec_next_shot", _next];
        private _id = _next toFixed 0;
        _projectile setVariable ["aarma_rec_shot_id", _id];
        _batch pushBack ([
            time toFixed 3, _id, [_source] call _entity, [_instigator] call _entity, typeOf _projectile
        ] + ((getPosASL _projectile) apply {_x toFixed 1}));
        _projectile addEventHandler ["HitPart", {
            [AARMA_REC_KIND_IMPACT, _this] call (uiNamespace getVariable "aarma_fnc_recordCombat");
        }];
        _projectile addEventHandler ["HitExplosion", {
            [AARMA_REC_KIND_IMPACT, _this, "splash"] call (uiNamespace getVariable "aarma_fnc_recordCombat");
        }];
    };
    case AARMA_REC_KIND_IMPACT: {
        _args params ["_projectile", "_target", "_source", "_where"];
        (getShotParents _projectile) params ["_platform", "_instigator"];
        if (isNull _source) then {_source = _platform};
        _important = _instigator isEqualTo player || {_target isEqualTo player} || {_target isEqualTo vehicle player};
        private _batch = [_kind, _important, [10, 12] select _important] call _budget;
        if (isNil "_batch") exitWith {};
        if (_mode == "splash") then {
            _where = (_where param [0, []]) param [0, []];
        };
        if (count _where != 3) exitWith {};
        private _targetID = if (!isNull _target && {_target isKindOf "AllVehicles"}) then {[_target] call _entity} else {""};
        _batch pushBack ([
            time toFixed 3, _projectile getVariable ["aarma_rec_shot_id", ""], _targetID,
            [_source] call _entity, [_instigator] call _entity, typeOf _projectile
        ] + (_where apply {_x toFixed 1}) + [_mode]);
    };
    case AARMA_REC_KIND_HIT: {
        _args params ["_target", "_source", "", "_instigator"];
        _important = _target isEqualTo player || {_target isEqualTo vehicle player} || {_instigator isEqualTo player};
        if (!_important && {_target distance player > COMBAT_RADIUS_M}) exitWith {};
        private _batch = [_kind, _important, [6, 8] select _important] call _budget;
        if (isNil "_batch") exitWith {};
        private _position = if (isNull _source) then {["", "", ""]} else {(getPosASL _source) apply {_x toFixed 1}};
        _batch pushBack ([
            time toFixed 3, [_target] call _entity, [_source] call _entity, [_instigator] call _entity,
            damage _target toFixed 3
        ] + _position);
    };
    case AARMA_REC_KIND_SUPPRESSION: {
        _args params ["_target", "_distanceM", "_source", "_instigator", "_projectile", "_ammo"];
        if (_target isNotEqualTo player) exitWith {};
        private _batch = [_kind, true, 6] call _budget;
        if (isNil "_batch") exitWith {};
        private _position = if (isNull _source) then {["", "", ""]} else {(getPosASL _source) apply {_x toFixed 1}};
        private _id = if (isNull _projectile) then {""} else {_projectile getVariable ["aarma_rec_shot_id", ""]};
        _batch pushBack ([
            time toFixed 3, _id, [_target] call _entity, [_source] call _entity,
            [_instigator] call _entity, _ammo, _distanceM toFixed 1
        ] + _position);
    };
};
