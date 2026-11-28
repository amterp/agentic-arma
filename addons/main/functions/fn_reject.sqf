#include "..\protocol.hpp"

params ["_ticket", "_response", "_message"];

_response set [AARMA_FIELD_OUTCOME, AARMA_REJECTED];
_response set [AARMA_FIELD_MESSAGE, _message];
[_ticket, _response] call (uiNamespace getVariable "aarma_fnc_reply");
