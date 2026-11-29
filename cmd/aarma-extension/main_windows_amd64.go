//go:build cgo

package main

/*
#include <string.h>
*/
import "C"

import (
	"context"
	"crypto/rand"
	"errors"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"github.com/amterp/agentic-arma/internal/bridge/pipeserver"
	"github.com/amterp/agentic-arma/internal/bridge/transport"
	"github.com/amterp/agentic-arma/internal/buildversion"
	"github.com/amterp/agentic-arma/internal/playthrough/recorder"
	"github.com/amterp/agentic-arma/internal/playthrough/recorder/disk"
)

var extension = transport.NewExtension(rand.Text(), context.WithTimeout, wake)
var listenerMu sync.Mutex
var listenerCancel context.CancelFunc
var listenerDone chan struct{}

// playthroughs is nil when Local AppData cannot be located, and then no
// recording opens.
var playthroughs = newRecorder()

func newRecorder() *recorder.Recorder {
	dir, err := disk.LocalAppData()
	if err != nil {
		return nil
	}
	return recorder.New(recorder.Config{
		FS:  dir,
		Now: time.Now,
		// rand.Text is base32 in upper case; a recording's name is lower.
		RandomName: func() string { return strings.ToLower(rand.Text()[:8]) },
		QueueLines: recorder.DefaultQueueLines,
	})
}

// What rec_open answers when it opens no recording, for the addon to tell a
// full directory, which the user can fix, from the rest.
const (
	recordingFull        = "full"
	recordingInvalid     = "invalid"
	recordingUnavailable = "unavailable"
)

func openRecording(formatVersion, event string) (string, bool) {
	if playthroughs == nil {
		return recordingUnavailable, false
	}
	header := recorder.Header{PID: syscall.Getpid(), Extension: "aarma " + buildversion.Value, Generation: extension.Generation()}
	id, err := playthroughs.Open(header, formatVersion, event)
	switch {
	case errors.Is(err, recorder.ErrFull):
		return recordingFull, false
	case errors.Is(err, recorder.ErrInvalid):
		return recordingInvalid, false
	case err != nil:
		return recordingUnavailable, false
	}
	return id, true
}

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
	case command == "rec_open" && len(args) == 2:
		result, ok = openRecording(args[0], args[1])
	case command == "rec" && len(args) == 2:
		ok = playthroughs != nil && playthroughs.Append(args[0], args[1])
	case command == "rec_close" && len(args) == 0:
		if playthroughs != nil {
			playthroughs.Close()
		}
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
