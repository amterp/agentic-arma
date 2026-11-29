class CfgPatches {
    class aarma_main {
        name = "agentic-arma";
        units[] = {};
        weapons[] = {};
        requiredVersion = 2.18;
        requiredAddons[] = {"A3_Ui_F", "3DEN"};
    };
};

class CfgFunctions {
    class aarma {
        class main {
            file = "\z\aarma\addons\main\functions";
            class preStart { preStart = 1; };
            class preInit { preInit = 1; };
            class register {};
            class mode {};
            class suspend {};
            class pump {};
            class dispatch {};
            class hello {};
            class execute {};
            class onScriptError {};
            class finishExec {};
            class reply {};
            class admit {};
            class admitPreview {};
            class reject {};
            class claim {};
            class complete {};
            class value {};
            class edenMission {};
            class edenSave {};
            class edenSetAttribute {};
            class edenID {};
            class edenCounts {};
            class edenKind {};
            class edenReadEntity {};
            class edenScene {};
            class edenWaypoints {};
            class edenCreate {};
            class edenGroupRefs {};
            class edenDelete {};
            class edenGroup {};
            class screenshot {};
            class previewStart {};
            class previewState {};
            class missionEnd {};
            class debriefingClose {};
        };
    };
};

class Cfg3DEN {
    class EventHandlers {
        class aarma {
            onTerrainNew = "['eden'] call (uiNamespace getVariable 'aarma_fnc_register')";
            onMissionNew = "['eden'] call (uiNamespace getVariable 'aarma_fnc_register')";
            onMissionLoad = "['eden'] call (uiNamespace getVariable 'aarma_fnc_register')";
            onMissionPreview = "uiNamespace setVariable ['aarma_previews', (uiNamespace getVariable ['aarma_previews', 0]) + 1]; ['preview'] call (uiNamespace getVariable 'aarma_fnc_register')";
            onMissionSave = "uiNamespace setVariable ['aarma_saves', (uiNamespace getVariable ['aarma_saves', 0]) + 1]";
            onMissionPreviewEnd = "['eden'] call (uiNamespace getVariable 'aarma_fnc_register')";
        };
    };
};

class RscText;
class RscStandardDisplay;
class RscDisplayMain: RscStandardDisplay {
    class controls {
        class aarma_hook: RscText {
            idc = -1;
            x = 0;
            y = 0;
            w = 0;
            h = 0;
            onLoad = "[] call (uiNamespace getVariable 'aarma_fnc_suspend')";
        };
    };
};
class RscDisplayDebriefing: RscStandardDisplay {
    class controls {
        class aarma_hook: RscText {
            idc = -1;
            x = 0;
            y = 0;
            w = 0;
            h = 0;
            onLoad = "['debriefing'] call (uiNamespace getVariable 'aarma_fnc_register')";
        };
    };
};
