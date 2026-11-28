//go:build cgo

package main

/*
#include <stdlib.h>

typedef int (*engine_callback)(const char *, const char *, const char *);

static void wake_engine(void *callback, const char *function) {
	((engine_callback)callback)("aarma", function, "");
}
*/
import "C"

import (
	"sync/atomic"
	"unsafe"

	"github.com/amterp/agentic-arma/internal/bridge/transport"
)

var engineCallback atomic.Pointer[byte]

func registerCallback(callback unsafe.Pointer) {
	engineCallback.Store((*byte)(callback))
}

func wake() {
	callback := engineCallback.Load()
	if callback == nil {
		return
	}
	function := C.CString(transport.CallbackFunction)
	defer C.free(unsafe.Pointer(function))
	C.wake_engine(unsafe.Pointer(callback), function)
}
