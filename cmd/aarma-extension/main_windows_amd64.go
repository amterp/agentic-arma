//go:build cgo

package main

/*
#include <string.h>
*/
import "C"

import (
	"context"
	"crypto/rand"
	"sync"
	"unsafe"

	"github.com/amterp/agentic-arma/internal/bridge/pipeserver"
	"github.com/amterp/agentic-arma/internal/bridge/transport"
	"github.com/amterp/agentic-arma/internal/buildversion"
)

var extension = transport.NewExtension(rand.Text(), context.WithTimeout, wake)
var listenerMu sync.Mutex
var listenerCancel context.CancelFunc
var listenerDone chan struct{}

func main() {}

func start() (string, bool) {
	listenerMu.Lock()
	defer listenerMu.Unlock()
	if listenerDone != nil {
		select {
		case <-listenerDone:
			listenerDone = nil
			listenerCancel = nil
		default:
			if listenerCancel != nil {
				return extension.Generation(), true
			}
			return "busy", false
		}
	}
	listener, err := pipeserver.Listen()
	if err != nil {
		return "could not open the bridge pipe", false
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	listenerCancel, listenerDone = cancel, done
	go func() {
		defer close(done)
		defer listener.Close()
		defer func() { _ = recover() }()
		_ = listener.Serve(ctx, extension.Serve)
	}()
	return extension.Generation(), true
}

func stop() {
	listenerMu.Lock()
	defer listenerMu.Unlock()
	if listenerCancel != nil {
		listenerCancel()
		listenerCancel = nil
	}
}

//export RVExtensionVersion
func RVExtensionVersion(output *C.char, outputBytes C.int) {
	defer func() { _ = recover() }()
	writeOutput(output, outputBytes, "aarma "+buildversion.Value)
}

//export RVExtensionRegisterCallback
func RVExtensionRegisterCallback(callback unsafe.Pointer) {
	defer func() { _ = recover() }()
	registerCallback(callback)
}

//export RVExtension
func RVExtension(output *C.char, outputBytes C.int, _ *C.char) {
	defer func() { _ = recover() }()
	writeOutput(output, outputBytes, "")
}

//export RVExtensionArgs
func RVExtensionArgs(output *C.char, outputBytes C.int, function *C.char, argv **C.char, argc C.int) (code C.int) {
	defer func() {
		if recover() != nil {
			code = 1
		}
	}()
	writeOutput(output, outputBytes, "")
	command, ok := boundedString(function, 16)
	if !ok || argc < 0 || argc > 2 || (argc > 0 && argv == nil) {
		return 1
	}
	args := make([]string, int(argc))
	for i, input := range unsafe.Slice(argv, int(argc)) {
		maxArgumentBytes := 32
		if i == 1 {
			maxArgumentBytes = 2*transport.MaxBodyBytes + 2
		}
		text, ok := boundedString(input, maxArgumentBytes)
		if !ok {
			return 1
		}
		args[i], ok = transport.UnquoteArgument(text)
		if !ok {
			return 1
		}
	}
	var result string
	switch {
	case command == "start" && len(args) == 0:
		result, ok = start()
	case command == "stop" && len(args) == 0:
		stop()
		ok = true
	default:
		result, ok = extension.Call(command, args, int(outputBytes))
	}
	writeOutput(output, outputBytes, result)
	if !ok {
		return 1
	}
	return 0
}

func boundedString(input *C.char, maxBytes int) (string, bool) {
	if input == nil {
		return "", false
	}
	n := C.strnlen(input, C.size_t(maxBytes+1))
	if n > C.size_t(maxBytes) {
		return "", false
	}
	return C.GoStringN(input, C.int(n)), true
}

func writeOutput(output *C.char, outputBytes C.int, text string) {
	if output == nil || outputBytes <= 0 {
		return
	}
	buffer := unsafe.Slice((*byte)(unsafe.Pointer(output)), int(outputBytes))
	n := copy(buffer[:len(buffer)-1], text)
	buffer[n] = 0
}
