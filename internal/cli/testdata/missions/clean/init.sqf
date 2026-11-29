#include "include/message.hpp"
hint READY_MESSAGE;
player addEventHandler ["GetInMan", { hint "aboard"; }];
player addEventHandler ["GetOutMan", { hint "dismounted"; }];
moveOut player;
