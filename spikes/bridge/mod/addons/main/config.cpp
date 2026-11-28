class CfgPatches {
    class aarma_spike_main {
        name = "agentic-arma bridge spike";
        units[] = {};
        weapons[] = {};
        requiredVersion = 2.14;
        requiredAddons[] = {"A3_Ui_F", "3DEN"};
    };
};

class CfgFunctions {
    class aarma_spike {
        class main {
            file = "\z\aarma_spike\addons\main\functions";
            class preStart { preStart = 1; };
            class preInit { preInit = 1; };
            class register {};
            class context {};
            class onCallback {};
            class onFrame {};
            class run {};
            class pollLoop {};
            class onScriptError {};
        };
    };
};

// One registration per editor event, so the log shows which of them fire
// and whether a handler added by an earlier one is still alive.
class Cfg3DEN {
    class EventHandlers {
        class aarma_spike {
            onTerrainNew = "['3den:onTerrainNew'] call (uiNamespace getVariable 'aarma_spike_fnc_register')";
            onMissionNew = "['3den:onMissionNew'] call (uiNamespace getVariable 'aarma_spike_fnc_register')";
            onMissionLoad = "['3den:onMissionLoad'] call (uiNamespace getVariable 'aarma_spike_fnc_register')";
            onMissionPreview = "['3den:onMissionPreview'] call (uiNamespace getVariable 'aarma_spike_fnc_register')";
            onMissionPreviewEnd = "['3den:onMissionPreviewEnd'] call (uiNamespace getVariable 'aarma_spike_fnc_register')";
        };
    };
};

class RscText;
class RscStandardDisplay;
class RscDisplayMain: RscStandardDisplay {
    class controls {
        class aarma_spike_hook: RscText {
            idc = -1;
            x = 0;
            y = 0;
            w = 0;
            h = 0;
            onLoad = "['mainMenu:onLoad'] call (uiNamespace getVariable 'aarma_spike_fnc_register'); ['mainMenu:spawn'] call (uiNamespace getVariable 'aarma_spike_fnc_pollLoop')";
        };
    };
};
class RscDisplayDebriefing: RscStandardDisplay {
    class controls {
        class aarma_spike_hook: RscText {
            idc = -1;
            x = 0;
            y = 0;
            w = 0;
            h = 0;
            onLoad = "['debriefing:onLoad'] call (uiNamespace getVariable 'aarma_spike_fnc_register'); ['debriefing:spawn'] call (uiNamespace getVariable 'aarma_spike_fnc_pollLoop')";
        };
    };
};
