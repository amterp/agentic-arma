#include "..\protocol.hpp"

params ["_ticket", "_response"];

_response set [AARMA_FIELD_OUTCOME, AARMA_COMPLETED];
[_ticket, _response] call (uiNamespace getVariable "aarma_fnc_reply");
