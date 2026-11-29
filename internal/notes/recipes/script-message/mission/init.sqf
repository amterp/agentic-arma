// Shown one after another, a few seconds apart, so each can be read.
[] spawn {
    sleep 3;
    hint "Convoy sighted north of the bridge.";
    sleep 5;
    systemChat "Convoy sighted north of the bridge.";
    sleep 5;
    player sideChat "Moving to intercept.";
    messagesSent = true;
};
