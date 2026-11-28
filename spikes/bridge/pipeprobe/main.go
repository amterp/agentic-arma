//go:build windows

// pipeprobe is the control for the remote-client test: a pipe with the
// extension's security descriptor but, unless -reject is given, without
// PIPE_REJECT_REMOTE_CLIENTS. A path that reaches this pipe and not the
// extension's shows the flag is what refused it.
package main

import (
	"flag"
	"fmt"
	"os"
	"time"

	"github.com/amterp/agentic-arma/spikes/bridge/pipe"
)

func main() {
	reject := flag.Bool("reject", false, "set PIPE_REJECT_REMOTE_CLIENTS")
	seconds := flag.Int("seconds", 60, "how long to serve before exiting")
	flag.Parse()

	listener, err := pipe.Listen(pipe.ProbeName, *reject)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	fmt.Printf("listening on %s reject=%t sddl=%s\n", pipe.ProbeName, *reject, listener.SDDL)

	go func() {
		for {
			if err := listener.Accept(); err != nil {
				fmt.Println("accept:", err)
			} else {
				fmt.Println("client connected")
			}
			listener.Disconnect()
		}
	}()
	time.Sleep(time.Duration(*seconds) * time.Second)
}
