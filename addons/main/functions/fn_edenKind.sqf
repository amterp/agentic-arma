#include "..\protocol.hpp"

params ["_entity"];
private _kinds = AARMA_EDEN_KINDS;
private _index = all3DENEntities findIf {_x isEqualType [] && {_entity in _x}};
if (_index < 0) exitWith {""};
_kinds param [_index, ""]
