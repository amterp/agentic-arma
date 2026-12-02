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
            class screenshotCamera {};
            class cameraCapture {};
            class previewStart {};
            class previewState {};
            class previewOrigin {};
            class missionEnd {};
            class missionEnding {};
            class watchAlive {};
            class say {};
            class debriefingClose {};
            class editorEvent {};
            class editorState {};
            class edenState {};
            class edenOpenMission {};
            class gameInfo {};
            class configClasses {};
            class functionHeads {};
            class edenAttributes {};
            class edenSetAttributes {};
            class edenConnect {};
            class edenConnections {};
            class edenRoles {};
            class editorCamera {};
            class edenMissionGet {};
            class edenMissionSet {};
            class edenMissionNames {};
            class recordStart {};
            class recordTick {};
            class recordEvent {};
            class recordEntity {};
            class recordRows {};
            class recordSample {};
            class recordCut {};
            class recordFeedback {};
            class recordClose {};
            class recordCombat {};
            class recordCombatBudget {};
            class recordDetails {};
        };
    };
};

// The preprocessor does not expand a macro inside a string, so each
// handler is written out.
class Cfg3DEN {
    class EventHandlers {
        class aarma {
            onTerrainNew = "['eden'] call (uiNamespace getVariable 'aarma_fnc_register')";
            onMissionNew = "['load'] call (uiNamespace getVariable 'aarma_fnc_editorEvent'); ['eden'] call (uiNamespace getVariable 'aarma_fnc_register')";
            onMissionLoad = "['load'] call (uiNamespace getVariable 'aarma_fnc_editorEvent'); ['eden'] call (uiNamespace getVariable 'aarma_fnc_register')";
            // Returning true from this event cancels the preview.
            onBeforeMissionPreview = "['before_preview'] call (uiNamespace getVariable 'aarma_fnc_editorEvent'); false";
            onMissionPreview = "['preview'] call (uiNamespace getVariable 'aarma_fnc_editorEvent'); ['preview'] call (uiNamespace getVariable 'aarma_fnc_register')";
            onMissionSave = "['save'] call (uiNamespace getVariable 'aarma_fnc_editorEvent')";
            onMissionPreviewEnd = "['preview_end'] call (uiNamespace getVariable 'aarma_fnc_editorEvent'); ['eden'] call (uiNamespace getVariable 'aarma_fnc_register')";
            // History changes alone miss undo and redo. Entities being added
            // and removed are left out: each such edit also raises one of
            // these, and the editor re-adds every entity after a preview.
            onHistoryChange = "['change'] call (uiNamespace getVariable 'aarma_fnc_editorEvent')";
            onUndo = "['change'] call (uiNamespace getVariable 'aarma_fnc_editorEvent')";
            onRedo = "['change'] call (uiNamespace getVariable 'aarma_fnc_editorEvent')";
            onMissionAttributeChanged = "['change'] call (uiNamespace getVariable 'aarma_fnc_editorEvent')";
            onEntityAttributeChanged = "['change'] call (uiNamespace getVariable 'aarma_fnc_editorEvent')";
            onEntityParentChanged = "['parent_change'] call (uiNamespace getVariable 'aarma_fnc_editorEvent')";
        };
    };
};

class RscText;
class RscEdit;
class RscStandardDisplay;

// The box the player types feedback into. One line near the bottom of the
// screen; Enter submits and Escape closes it.
class aarma_feedback {
    idd = -1;
    movingEnable = 0;
    onLoad = "['load', _this select 0] call (uiNamespace getVariable 'aarma_fnc_recordFeedback')";
    onKeyDown = "if ((_this select 1) in [28, 156]) then {['submit', _this select 0] call (uiNamespace getVariable 'aarma_fnc_recordFeedback'); true} else {false}";
    class controlsBackground {
        class Label: RscText {
            idc = -1;
            text = "Message to the agent ( ! first = a request for now. Enter sends, Esc cancels )";
            x = "safeZoneX + safeZoneW * 0.25";
            y = "safeZoneY + safeZoneH * 0.80";
            w = "safeZoneW * 0.5";
            h = "safeZoneH * 0.03";
            colorBackground[] = {0, 0, 0, 0.7};
        };
    };
    class controls {
        class Input: RscEdit {
            idc = 101;
            x = "safeZoneX + safeZoneW * 0.25";
            y = "safeZoneY + safeZoneH * 0.83";
            w = "safeZoneW * 0.5";
            h = "safeZoneH * 0.04";
            colorBackground[] = {0, 0, 0, 0.7};
        };
    };
};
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

// Read by the conformance cases through config_classes: invented classes
// whose every value is known, so a case can compare whole rows.
class aarma_conformance {
    first = 1;
    class Alpha {
        label = "alpha";
        amount = 3;
        list[] = {1, "two", {3, 4}};
    };
    between = "a property between two classes";
    class Beta: Alpha {
        label = "bêta ünï";
    };
    class Gamma {
        label = "xxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxééyyyyyyyyyyyyyyyyyyyyyyyyyyyyyyyyyyyyyyyyyyyyyyyyyy";
    };
    last = 2;
};
