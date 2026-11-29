#include "..\protocol.hpp"

params ["_ticket", "_response"];

private _encoded = toJSON _response;
private _sizeBytes = count _encoded;
// Inspect non-ASCII characters only if their encoding can exceed the frame.
if (_sizeBytes > AARMA_MAX_BODY_BYTES / 4 && {_sizeBytes <= AARMA_MAX_BODY_BYTES}) then {
    {
        if (_x >= 128) then {
            _sizeBytes = _sizeBytes + ([([3, 2] select (_x < 65536)), 1] select (_x < 2048));
        };
    } forEach toArray _encoded;
};
if (_sizeBytes > AARMA_MAX_BODY_BYTES) then {
    // A typed operation's reply keeps only what every reply carries.
    if ((_response get AARMA_FIELD_OPERATION) == AARMA_OP_EXEC) then {
        _response deleteAt AARMA_FIELD_VALUE;
    } else {
        {
            if !(_x in [AARMA_FIELD_VERSION, AARMA_FIELD_OPERATION, AARMA_FIELD_ID]) then {
                _response deleteAt _x;
            };
        } forEach (keys _response);
    };
    _response set [AARMA_FIELD_OUTCOME, AARMA_RESULT_TOO_LARGE];
    _response set [AARMA_FIELD_MESSAGE, "result exceeds the bridge frame limit"];
    _encoded = toJSON _response;
};
"aarma" callExtension ["reply", [_ticket, _encoded]];
