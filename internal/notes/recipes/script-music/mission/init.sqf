[] spawn {
    waitUntil { !isNull player && { time >= 6 } };

    // Replace the selection below with a class from aarma music in your mission.
    private _tracks = "isArray (_x >> 'sound') && { ((getArray (_x >> 'sound')) param [0, '']) != '' } && { getNumber (_x >> 'duration') > 30 }"
        configClasses (configFile >> "CfgMusic");
    if (_tracks isEqualTo []) exitWith {
        systemChat "Music example: no installed track with a declared duration over 30 seconds.";
    };
    musicExampleTrack = configName (_tracks select 0);
    playMusic musicExampleTrack;

    private _speaker = (createGroup west) createUnit ["B_Soldier_F", player getPos [20, 0], [], 0, "NONE"];
    _speaker kbAddTopic ["music_example", "dialogue\music_example.bikb"];
    player kbAddTopic ["music_example", "dialogue\music_example.bikb"];

    sleep 1;
    musicExampleEntryVolume = musicVolume;
    0.5 fadeMusic (0.25 * musicExampleEntryVolume);
    sleep 0.75;
    musicExampleLineStartedAtS = time;
    _speaker kbTell [player, "music_example", "sky", true];
    waitUntil { _speaker kbWasSaid [player, "music_example", "sky", 3] };
    musicExampleLineEndedAtS = time;
    0.5 fadeMusic musicExampleEntryVolume;

    waitUntil { time >= 13 };
    playMusic "";
};
