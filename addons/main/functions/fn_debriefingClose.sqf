#include "..\protocol.hpp"

params ["_ticket", "", "", "", "_response"];
if !(_this call (uiNamespace getVariable "aarma_fnc_admitPreview")) exitWith {};

[_ticket, _response] call (uiNamespace getVariable "aarma_fnc_complete");
(findDisplay 50) closeDisplay 1;
