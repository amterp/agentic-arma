// Gives the player close air support on call from the comm menu (0-8):
// a Support Requester module and a virtual CAS provider, made by script so
// the mission's files hold everything. In Eden, place the same two modules,
// sync the requester with the player and with the provider, and skip this.
[] spawn {
    // The link waits five seconds of mission time only so a test can see
    // the menu without it first.
    sleep 5;
    private _logic = createGroup sideLogic;
    supportRequester = _logic createUnit ["SupportRequester", getPos player, [], 0, "NONE"];
    // A virtual provider brings its own aircraft: no unit has to be placed.
    supportProvider = _logic createUnit ["SupportProvider_Virtual_CAS_Heli", getPos player, [], 0, "NONE"];
    // The requester reads a limit for every kind of support, and logs an
    // error for each one left unset. -1 is no limit, 0 is none.
    {
        supportRequester setVariable [format ["BIS_SUPP_limit_%1", _x], [0, -1] select (_x == "CAS_Heli"), true];
    } forEach ["Artillery", "CAS_Heli", "CAS_Bombing", "UAV", "Drop", "Transport"];
    // A module made by script runs its function only when called. The
    // functions are the ones `aarma modules` names for each class.
    [supportRequester, [], true] call BIS_fnc_moduleSupportsInitRequester;
    [supportProvider, [], true] call BIS_fnc_moduleSupportsInitProviderVirtual;
    // Arguments: the unit that calls, the requester, the provider.
    [player, supportRequester, supportProvider] call BIS_fnc_addSupportLink;
};
