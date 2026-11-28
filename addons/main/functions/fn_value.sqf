// Renders one engine value as the protocol's tagged value. Numbers go as
// text because the engine's JSON encoder rounds them to six digits.
if (isNil {_this select 0}) exitWith {["nil"]};
params ["_value"];

if (_value isEqualType "") exitWith {["s", _value]};
if (_value isEqualType true) exitWith {["b", _value]};
if (_value isEqualType 0 && {finite _value}) exitWith {["n", _value toFixed 20]};
if (_value isEqualType []) exitWith {
    private _items = [];
    {
        if (isNil "_x") then {
            _items pushBack ["nil"];
        } else {
            _items pushBack ([_x] call (uiNamespace getVariable "aarma_fnc_value"));
        };
    } forEach _value;
    ["a", _items]
};
["other", typeName _value, str _value]
