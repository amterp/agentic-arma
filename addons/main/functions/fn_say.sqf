#include "..\protocol.hpp"
#include "..\recording.hpp"

// Speaks one line in the running mission, as one of its units or as a
// side's headquarters. The request is data only: every engine call is
// built here, and the sound is a file name looked up in the mission's own
// folder.
params ["_ticket", "", "", "_request", "_response"];
if !(_this call (uiNamespace getVariable "aarma_fnc_admit")) exitWith {};

private _fields = [AARMA_FIELD_TEXT, AARMA_FIELD_CHANNEL, AARMA_FIELD_SPEAKER, AARMA_FIELD_HQ_SIDE, AARMA_FIELD_HQ_IDENTITY, AARMA_FIELD_SOUND]
    apply {_request getOrDefault [_x, ""]};
if (_fields findIf {isNil "_x" || {!(_x isEqualType "")}} >= 0) exitWith {
    [_ticket, _response, AARMA_INVALID_ARGUMENTS] call (uiNamespace getVariable "aarma_fnc_reject");
};
_fields params ["_text", "_channel", "_speaker", "_hqSide", "_hqIdentity", "_sound"];
private _hq = _hqSide != "";
private _system = _channel == AARMA_SAY_CHANNEL_SYSTEM;
// count gives a string's length in bytes; the limit is in characters.
private _valid = _text != "" && {count toArray _text <= AARMA_MAX_SAY_TEXT_CHARS} &&
    {_channel in [AARMA_SAY_CHANNEL_SIDE, AARMA_SAY_CHANNEL_COMMAND, AARMA_SAY_CHANNEL_GROUP, AARMA_SAY_CHANNEL_VEHICLE,
        AARMA_SAY_CHANNEL_GLOBAL, AARMA_SAY_CHANNEL_DIRECT, AARMA_SAY_CHANNEL_SYSTEM]} &&
    {_speaker == "" || {_speaker regexMatch AARMA_SAY_SPEAKER_PATTERN}} &&
    {!_hq || {_hqSide in AARMA_SAY_SIDES}} &&
    {[_hqIdentity == "", _hqIdentity regexMatch AARMA_SAY_IDENTITY_PATTERN] select _hq} &&
    {[(_speaker == "") isNotEqualTo !_hq, _speaker == "" && {!_hq}] select _system} &&
    {!_hq || {_channel in [AARMA_SAY_CHANNEL_SIDE, AARMA_SAY_CHANNEL_COMMAND]}} &&
    {_sound == "" || {_sound regexMatch AARMA_SAY_SOUND_PATTERN && {!(_sound regexMatch AARMA_SAY_SOUND_DEVICE_PATTERN)}}};
if !(_valid) exitWith {
    [_ticket, _response, AARMA_INVALID_ARGUMENTS] call (uiNamespace getVariable "aarma_fnc_reject");
};
if !([_ticket] call (uiNamespace getVariable "aarma_fnc_claim")) exitWith {};

private _unit = objNull;
private _problem = "";
if (_speaker != "") then {
    if (_speaker == AARMA_SAY_PLAYER) then {
        _unit = player;
    } else {
        // A variable can hold anything; only an object is a speaker.
        private _named = missionNamespace getVariable [_speaker, objNull];
        if (!isNil "_named" && {_named isEqualType objNull}) then {
            _unit = _named;
        };
    };
    if (isNull _unit) then {
        private _everyone = allUnits + allDeadMen;
        private _index = _everyone findIf {hashValue _x == _speaker};
        if (_index >= 0) then {
            _unit = _everyone select _index;
        };
    };
    _problem = call {
        if (isNull _unit) exitWith {AARMA_SAY_NO_UNIT};
        if !(alive _unit) exitWith {AARMA_SAY_UNIT_DEAD};
        // A unit on foot has no vehicle channel, and the line would reach nobody.
        if (_channel == AARMA_SAY_CHANNEL_VEHICLE && {isNull objectParent _unit}) exitWith {AARMA_SAY_UNIT_ON_FOOT};
        ""
    };
};
private _headquarters = [];
if (_hq) then {
    if (!isClass (missionConfigFile >> "CfgHQIdentities" >> _hqIdentity) && {!isClass (configFile >> "CfgHQIdentities" >> _hqIdentity)}) then {
        _problem = AARMA_SAY_NO_IDENTITY;
    };
    _headquarters = [[west, east, independent, civilian] select (AARMA_SAY_SIDES find _hqSide), _hqIdentity];
};
_response set [AARMA_FIELD_PROBLEM, _problem];
_response set [AARMA_FIELD_SOUND_DURATION_S, 0];
if (_problem != "") exitWith {
    [_ticket, _response] call (uiNamespace getVariable "aarma_fnc_complete");
};

// Recorded here, before the engine is asked: the recorder's chat handler
// does not see a headquarters' line, nor one on a side the player is not on.
private _event = [
    [AARMA_REC_FIELD_CHANNEL, _channel],
    [AARMA_REC_FIELD_TEXT, [_text, AARMA_REC_MAX_TEXT_CHARS] call (uiNamespace getVariable "aarma_fnc_recordCut")]
];
if (!isNull _unit) then {
    _event pushBack [AARMA_REC_FIELD_UNIT_ID, [_unit] call (uiNamespace getVariable "aarma_fnc_recordEntity")];
};
if (_hq) then {
    _event append [[AARMA_REC_FIELD_SIDE, _hqSide], [AARMA_REC_FIELD_IDENTITY, _hqIdentity]];
};
if (_sound != "") then {
    _event pushBack [AARMA_REC_FIELD_SOUND, _sound];
};
[AARMA_REC_KIND_SAY, _event] call (uiNamespace getVariable "aarma_fnc_recordEvent");

private _from = [_unit, _headquarters] select _hq;
switch (_channel) do {
    case AARMA_SAY_CHANNEL_SIDE: {_from sideChat _text};
    case AARMA_SAY_CHANNEL_COMMAND: {_from commandChat _text};
    case AARMA_SAY_CHANNEL_GROUP: {_unit groupChat _text};
    case AARMA_SAY_CHANNEL_VEHICLE: {(vehicle _unit) vehicleChat _text};
    case AARMA_SAY_CHANNEL_GLOBAL: {_unit globalChat _text};
    // The engine has no command for a text line on the direct channel. The
    // subtitle function reads its text as markup, so the two characters
    // that begin markup are written as their entities.
    case AARMA_SAY_CHANNEL_DIRECT: {
        [name _unit, (_text regexReplace ["&", "&amp;"]) regexReplace ["<", "&lt;"]] spawn BIS_fnc_showSubtitle;
    };
    case AARMA_SAY_CHANNEL_SYSTEM: {systemChat _text};
};
// A world sound at full file level is lost under the game's own mix, and is
// muffled for a player inside a vehicle: a line heard that way in a
// helicopter was inaudible. A radio line is heard in the ear, on the
// effects volume, raised to sit with the game's sounds (measured by ear,
// game 2.22.154089); only a direct line is spoken out loud at the speaker.
private _soundVolume = 5;
if (_sound != "") then {
    private _path = getMissionPath _sound;
    private _id = if (_channel == AARMA_SAY_CHANNEL_DIRECT) then {
        playSound3D [_path, _unit, !isNull objectParent _unit, getPosASL _unit, _soundVolume]
    } else {
        playSoundUI [_path, _soundVolume, 1, true]
    };
    _response set [AARMA_FIELD_SOUND_DURATION_S, (soundParams _id) param [2, 0]];
};
[_ticket, _response] call (uiNamespace getVariable "aarma_fnc_complete");
