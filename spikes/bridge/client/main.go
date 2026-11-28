//go:build windows

// spike-client sends requests to the spike extension's pipe.
//
//	spike-client exec [-via cb|poll|ext] [-n count] [-timeout ms] [-pipe path] <body | ->
//	spike-client sd [-pipe path]      print the pipe's owner and DACL as SDDL
//	spike-client open [-pipe path]    only try to open the pipe and report the result
package main

import (
	"bufio"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"sort"
	"strings"
	"time"

	"golang.org/x/sys/windows"

	"github.com/amterp/agentic-arma/spikes/bridge/pipe"
)

func main() {
	if len(os.Args) < 2 {
		fail("usage: spike-client exec|sd|open [flags] [body]")
	}
	flags := flag.NewFlagSet(os.Args[1], flag.ExitOnError)
	path := flags.String("pipe", pipe.Name, "pipe path")
	via := flags.String("via", "cb", "cb, poll or ext")
	count := flags.Int("n", 1, "how many times to send the request")
	timeoutMs := flags.Int("timeout", 10000, "how long the extension waits for SQF, in ms")
	_ = flags.Parse(os.Args[2:])

	switch os.Args[1] {
	case "open":
		file, err := open(*path, 0)
		if err != nil {
			fail(describe(err))
		}
		file.Close()
		fmt.Println("opened")
	case "sd":
		file, err := open(*path, 2*time.Second)
		if err != nil {
			fail(describe(err))
		}
		defer file.Close()
		descriptor, err := windows.GetSecurityInfo(windows.Handle(file.Fd()), windows.SE_KERNEL_OBJECT,
			windows.OWNER_SECURITY_INFORMATION|windows.DACL_SECURITY_INFORMATION)
		if err != nil {
			fail(describe(err))
		}
		fmt.Println(descriptor.String())
	case "exec":
		body := strings.Join(flags.Args(), " ")
		if body == "-" {
			input, err := io.ReadAll(os.Stdin)
			if err != nil {
				fail(err.Error())
			}
			body = strings.TrimSpace(string(input))
		}
		exec(*path, pipe.Request{Via: *via, Body: body, TimeoutMs: *timeoutMs}, *count)
	default:
		fail("unknown command " + os.Args[1])
	}
}

func exec(path string, request pipe.Request, count int) {
	file, err := open(path, 5*time.Second)
	if err != nil {
		fail(describe(err))
	}
	defer file.Close()
	reader := bufio.NewReaderSize(file, 4*1024*1024)
	encoded, _ := json.Marshal(request)
	encoded = append(encoded, '\n')

	var roundTrips []time.Duration
	failed := false
	for i := 0; i < count; i++ {
		started := time.Now()
		if _, err := file.Write(encoded); err != nil {
			fail("write: " + describe(err))
		}
		line, err := reader.ReadBytes('\n')
		if err != nil {
			fail("read: " + describe(err))
		}
		roundTrips = append(roundTrips, time.Since(started))
		var response pipe.Response
		if err := json.Unmarshal(line, &response); err != nil {
			fail("bad reply: " + err.Error())
		}
		failed = failed || response.Err != ""
		if count == 1 || response.Err != "" {
			fmt.Print(string(line))
		}
	}
	if count > 1 {
		sort.Slice(roundTrips, func(a, b int) bool { return roundTrips[a] < roundTrips[b] })
		fmt.Printf("n=%d min=%v median=%v p95=%v max=%v\n", count, roundTrips[0], roundTrips[count/2],
			roundTrips[count*95/100], roundTrips[count-1])
	}
	if failed {
		os.Exit(1)
	}
}

// open retries while the pipe's single instance is busy with another client
// or the game has not created it yet.
func open(path string, wait time.Duration) (*os.File, error) {
	deadline := time.Now().Add(wait)
	for {
		file, err := os.OpenFile(path, os.O_RDWR, 0)
		if err == nil {
			return file, nil
		}
		retryable := errors.Is(err, windows.ERROR_PIPE_BUSY) || errors.Is(err, windows.ERROR_FILE_NOT_FOUND)
		if !retryable || time.Now().After(deadline) {
			return nil, err
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func describe(err error) string {
	var errno windows.Errno
	if errors.As(err, &errno) {
		return fmt.Sprintf("%v (win32 error %d)", err, uint32(errno))
	}
	return err.Error()
}

func fail(message string) {
	fmt.Fprintln(os.Stderr, message)
	os.Exit(1)
}
