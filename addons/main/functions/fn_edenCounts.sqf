#include "..\protocol.hpp"

private _entities = all3DENEntities;
private _counts = createHashMap;
{
    if (_x != "") then {
        _counts set [_x, count (_entities param [_forEachIndex, []])];
    };
} forEach AARMA_EDEN_KINDS;
_counts
