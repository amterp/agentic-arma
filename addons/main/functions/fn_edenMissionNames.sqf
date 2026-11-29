#include "..\protocol.hpp"

// Whether sections and names pair up as one request's mission attributes.
params ["_sections", "_names"];
private _allowed = AARMA_EDEN_MISSION_SECTIONS;
!isNil "_sections" && {!isNil "_names"} && {_sections isEqualType []} && {_names isEqualType []} &&
{_names isNotEqualTo []} && {count _names <= AARMA_MAX_EDEN_ATTRIBUTES} && {count _sections == count _names} &&
{_sections findIf {
    private _section = _x;
    isNil "_section" || {_allowed findIf {_x isEqualTo _section} < 0}
} < 0} &&
{_names findIf {isNil "_x" || {!(_x isEqualType "")} || {_x == ""} || {count _x > AARMA_MAX_EDEN_ATTRIBUTE_NAME}} < 0}
