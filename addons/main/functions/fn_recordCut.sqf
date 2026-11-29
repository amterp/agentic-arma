#include "..\recording.hpp"

// Cuts a text to a number of characters and marks the cut, so no line the
// recorder builds can pass the extension's limit.
params ["_text", "_maxChars"];
if (!(_text isEqualType "")) then {
    _text = str _text;
};
if (count _text <= _maxChars) exitWith {_text};
(_text select [0, _maxChars]) + AARMA_REC_CUT_MARKER
