// Takes the request's ticket, so that it acts at most once.
params ["_ticket"];

private _claim = "aarma" callExtension ["claim", [_ticket]];
(_claim select 1) == 0 && {(_claim select 2) == 0}
