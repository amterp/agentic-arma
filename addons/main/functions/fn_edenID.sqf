#include "..\protocol.hpp"

!(isNil {_this select 0}) && {
    params ["_id"];
    _id isEqualType 0 && {_id >= 0} && {_id <= AARMA_MAX_EDEN_ID} && {_id == floor _id}
}
