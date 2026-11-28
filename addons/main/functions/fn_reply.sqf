#include "..\protocol.hpp"

params ["_ticket", "_response"];

private _encoded = toJSON _response;
if (count _encoded > AARMA_MAX_BODY_BYTES) then {
    _response deleteAt AARMA_FIELD_VALUE;
    _response set [AARMA_FIELD_OUTCOME, AARMA_RESULT_TOO_LARGE];
    _response set [AARMA_FIELD_MESSAGE, "result exceeds the bridge frame limit"];
    _encoded = toJSON _response;
};
"aarma" callExtension ["reply", [_ticket, _encoded]];
