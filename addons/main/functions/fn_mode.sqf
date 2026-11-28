#include "..\protocol.hpp"

if (isMultiplayer || {!hasInterface}) exitWith {""};
if (is3DEN) exitWith {AARMA_MODE_EDEN};
if (!isNull findDisplay 50) exitWith {
    ["", AARMA_MODE_DEBRIEFING] select (uiNamespace getVariable ["aarma_debriefAllowed", false])
};
if (is3DENPreview) exitWith {AARMA_MODE_PREVIEW};
if (!isNull findDisplay 46 && {isNull findDisplay 0}) exitWith {AARMA_MODE_SINGLE_PLAYER};
""
