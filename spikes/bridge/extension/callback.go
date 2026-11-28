package main

/*
#include <stdlib.h>

typedef int (*extension_callback)(char const *name, char const *function, char const *data);

static int invoke_callback(void *callback, char const *name, char const *function, char const *data) {
	return ((extension_callback)callback)(name, function, data);
}
*/
import "C"

import (
	"sync/atomic"
	"unsafe"
)

const callbackName = "aarma_spike"

// noCallback is returned by fire when the engine has not registered its
// callback. The engine itself returns -1 when its buffer is full.
const noCallback = -2

var engineCallback atomic.Pointer[byte]

// fire hands one event to the engine from whatever thread calls it and
// returns the engine's answer.
func fire(function, data string) int {
	callback := engineCallback.Load()
	if callback == nil {
		return noCallback
	}
	cName := C.CString(callbackName)
	cFunction := C.CString(function)
	cData := C.CString(data)
	defer C.free(unsafe.Pointer(cName))
	defer C.free(unsafe.Pointer(cFunction))
	defer C.free(unsafe.Pointer(cData))
	return int(C.invoke_callback(unsafe.Pointer(callback), cName, cFunction, cData))
}
