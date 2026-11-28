#include "..\protocol.hpp"

params ["_ticket", "_connection", "_mode", "_body"];

if (_mode != call (uiNamespace getVariable "aarma_fnc_mode")) exitWith {};

private _request = fromJSON _body;
if (isNil "_request" || {!(_request isEqualType createHashMap)}) exitWith {
    "aarma" callExtension ["reply", [_ticket, "{}"]];
};

private _op = _request getOrDefault [AARMA_FIELD_OPERATION, ""];
private _id = _request getOrDefault [AARMA_FIELD_ID, ""];
if (isNil "_op" || {isNil "_id"} || {!(_op isEqualType "")} || {!(_id isEqualType "")} || {_id == ""} || {count _id > 64}) exitWith {
    "aarma" callExtension ["reply", [_ticket, "{}"]];
};

private _response = createHashMapFromArray [
    [AARMA_FIELD_VERSION, AARMA_VERSION], [AARMA_FIELD_OPERATION, _op], [AARMA_FIELD_ID, _id]
];
((uiNamespace getVariable "aarma_handlers") getOrDefault [_op, ["", []]]) params ["_handler", "_modes"];
private _version = _request getOrDefault [AARMA_FIELD_VERSION, ""];
if (isNil "_version" || {_version isNotEqualTo AARMA_VERSION} || {_handler == ""}) exitWith {
    if (_op == AARMA_OP_STATUS) exitWith {
        _response set [AARMA_FIELD_MODE, _mode];
        _response set [AARMA_FIELD_CAPABILITIES, []];
        [_ticket, _response] call (uiNamespace getVariable "aarma_fnc_reply");
    };
    _response set [AARMA_FIELD_OUTCOME, AARMA_REJECTED];
    _response set [AARMA_FIELD_MESSAGE, "unsupported operation or protocol version"];
    [_ticket, _response] call (uiNamespace getVariable "aarma_fnc_reply");
};
[_ticket, _connection, _mode, _request, _response, _modes] call (uiNamespace getVariable _handler);
