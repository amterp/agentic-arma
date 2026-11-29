#include "..\protocol.hpp"

_this apply {
    private _group = get3DENEntity _x;
    createHashMapFromArray [
        [AARMA_FIELD_GROUP_ID, _x toFixed 0],
        [AARMA_FIELD_FOUND, _group isEqualType grpNull && {!isNull _group}]
    ]
}
