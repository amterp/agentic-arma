package main

// The four entry points the engine looks up by name. This file may hold only
// declarations in its cgo preamble because it uses //export.

import "C"

import (
	"fmt"
	"strings"
	"sync/atomic"
	"unsafe"
)

var (
	panicsRecovered atomic.Int64
	lastOutputSize  atomic.Int64
)

func main() {}

// A panic that crossed into the engine would take the game down, and a Go
// library cannot be unloaded and reloaded, so every entry point recovers.
func recoverInto(result *string) {
	if r := recover(); r != nil {
		panicsRecovered.Add(1)
		*result = fmt.Sprintf("panic: %v", r)
	}
}

func writeOutput(output *C.char, outputSize C.int, text string) int {
	if output == nil || outputSize <= 0 {
		return 0
	}
	buffer := unsafe.Slice((*byte)(unsafe.Pointer(output)), int(outputSize))
	n := copy(buffer[:len(buffer)-1], text)
	buffer[n] = 0
	return n
}

//export RVExtensionVersion
func RVExtensionVersion(output *C.char, outputSize C.int) {
	writeOutput(output, outputSize, "aarma-spike")
}

//export RVExtensionRegisterCallback
func RVExtensionRegisterCallback(callback unsafe.Pointer) {
	engineCallback.Store((*byte)(callback))
}

//export RVExtension
func RVExtension(output *C.char, outputSize C.int, function *C.char) {
	lastOutputSize.Store(int64(outputSize))
	var result string
	func() {
		defer recoverInto(&result)
		result = handle(C.GoString(function), nil, int(outputSize))
	}()
	writeOutput(output, outputSize, result)
}

//export RVExtensionArgs
func RVExtensionArgs(output *C.char, outputSize C.int, function *C.char, argv **C.char, argc C.int) C.int {
	lastOutputSize.Store(int64(outputSize))
	var result string
	func() {
		defer recoverInto(&result)
		args := make([]string, 0, int(argc))
		for _, arg := range unsafe.Slice(argv, int(argc)) {
			args = append(args, unquote(C.GoString(arg)))
		}
		result = handle(C.GoString(function), args, int(outputSize))
	}()
	return C.int(writeOutput(output, outputSize, result))
}

// The engine passes each string argument as SQF source: wrapped in double
// quotes, with inner quotes doubled.
func unquote(arg string) string {
	if len(arg) >= 2 && strings.HasPrefix(arg, `"`) && strings.HasSuffix(arg, `"`) {
		return strings.ReplaceAll(arg[1:len(arg)-1], `""`, `"`)
	}
	return arg
}
