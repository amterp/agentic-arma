package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/amterp/agentic-arma/spikes/bridge/pipe"
)

type queuedRequest struct {
	id   string
	body string
}

type sqfReply struct {
	text string
	meta []string
}

var (
	startOnce  sync.Once
	startError string
	pipeSDDL   string

	pollQueue = make(chan queuedRequest, 64)

	pendingMu sync.Mutex
	pending   = map[string]chan sqfReply{}

	nextRequestID atomic.Int64

	calls       atomic.Int64
	polls       atomic.Int64
	lastPollMs  atomic.Int64
	ticksSent   atomic.Int64
	tickEnabled atomic.Bool

	tickMu      sync.Mutex
	recentTicks []string

	burstMu     sync.Mutex
	burstReport = "none"
)

// handle runs one command. It is called on the game's main thread, so it
// only touches memory and channels; the pipe goroutine does the I/O.
func handle(function string, args []string, outputSize int) string {
	calls.Add(1)
	switch function {
	case "start":
		startOnce.Do(start)
		return fmt.Sprintf("pid=%d go=%s outputSize=%d callbackRegistered=%t sddl=%s err=%q",
			os.Getpid(), runtime.Version(), outputSize, engineCallback.Load() != nil, pipeSDDL, startError)
	case "poll":
		polls.Add(1)
		lastPollMs.Store(time.Now().UnixMilli())
		select {
		case request := <-pollQueue:
			return request.id + "|" + request.body
		default:
			return ""
		}
	case "reply":
		if len(args) < 2 {
			return "reply needs an id and a text"
		}
		pendingMu.Lock()
		waiter := pending[args[0]]
		pendingMu.Unlock()
		if waiter == nil {
			return "unknown id"
		}
		select {
		case waiter <- sqfReply{text: args[1], meta: args[2:]}:
			return "ok"
		default:
			return "already answered"
		}
	case "echo":
		return pattern(intArg(args, 0, 0))
	case "len":
		lengths := make([]string, 0, len(args))
		for _, arg := range args {
			lengths = append(lengths, strconv.Itoa(len(arg)))
		}
		return "argc=" + strconv.Itoa(len(args)) + " lengths=" + strings.Join(lengths, ",")
	case "sleep":
		time.Sleep(time.Duration(intArg(args, 0, 0)) * time.Millisecond)
		return "slept"
	case "burst":
		count, size := intArg(args, 0, 100), intArg(args, 1, 16)
		retry := len(args) > 2 && args[2] == "retry"
		go guard(func() { burst(count, size, retry) })
		return "started"
	case "burstresult":
		burstMu.Lock()
		defer burstMu.Unlock()
		return burstReport
	case "tick":
		tickEnabled.Store(len(args) == 0 || args[0] != "off")
		return fmt.Sprintf("tick=%t", tickEnabled.Load())
	case "stats":
		tickMu.Lock()
		ticks := strings.Join(recentTicks, ",")
		tickMu.Unlock()
		return fmt.Sprintf("calls=%d polls=%d msSinceLastPoll=%d ticksSent=%d recentTicks(n:ret)=%s panicsRecovered=%d outputSize=%d goroutines=%d",
			calls.Load(), polls.Load(), time.Now().UnixMilli()-lastPollMs.Load(), ticksSent.Load(), ticks,
			panicsRecovered.Load(), lastOutputSize.Load(), runtime.NumGoroutine())
	case "panic":
		panic("requested by the panic command")
	default:
		if rest, ok := strings.CutPrefix(function, "len:"); ok {
			return "length=" + strconv.Itoa(len(rest))
		}
		return "unknown command " + function
	}
}

func intArg(args []string, index, fallback int) int {
	if index >= len(args) {
		return fallback
	}
	// The engine prints a large SQF number in scientific notation (1e+006).
	value, err := strconv.ParseFloat(strings.TrimSpace(args[index]), 64)
	if err != nil {
		return fallback
	}
	return int(value)
}

// pattern returns n bytes whose last byte is always 'Z', so SQF can tell a
// complete reply from a truncated one.
func pattern(n int) string {
	if n <= 0 {
		return ""
	}
	return strings.Repeat("a", n-1) + "Z"
}

func guard(work func()) {
	defer func() {
		if recover() != nil {
			panicsRecovered.Add(1)
		}
	}()
	work()
}

func start() {
	listener, err := pipe.Listen(pipe.Name, true)
	if err != nil {
		startError = err.Error()
		return
	}
	pipeSDDL = listener.SDDL
	tickEnabled.Store(true)
	go guard(func() { serve(listener) })
	go guard(tick)
}

// tick fires one numbered callback a second, so the game's log shows in
// which states the callback is delivered.
func tick() {
	for {
		time.Sleep(time.Second)
		if !tickEnabled.Load() {
			continue
		}
		n := ticksSent.Add(1)
		ret := fire("tick", strconv.FormatInt(n, 10))
		tickMu.Lock()
		recentTicks = append(recentTicks, fmt.Sprintf("%d:%d", n, ret))
		if len(recentTicks) > 12 {
			recentTicks = recentTicks[1:]
		}
		tickMu.Unlock()
	}
}

func burst(count, size int, retry bool) {
	burstMu.Lock()
	burstReport = "running"
	burstMu.Unlock()

	started := time.Now()
	returns := make([]string, 0, count)
	refused, retries := 0, 0
	for i := 0; i < count; i++ {
		data := strconv.Itoa(i) + "|"
		if len(data) < size {
			data += strings.Repeat("x", size-len(data))
		}
		ret := fire("burst", data)
		for retry && ret < 0 && time.Since(started) < 10*time.Second {
			retries++
			time.Sleep(time.Millisecond)
			ret = fire("burst", data)
		}
		if ret < 0 {
			refused++
		}
		returns = append(returns, strconv.Itoa(ret))
	}

	report := fmt.Sprintf("count=%d size=%d retry=%t refused=%d retries=%d ms=%.1f returns=%s",
		count, size, retry, refused, retries, float64(time.Since(started).Microseconds())/1000, strings.Join(returns, ","))
	burstMu.Lock()
	burstReport = report
	burstMu.Unlock()
}

// serve handles one client at a time and one request at a time: read a
// line, get its answer, write a line.
func serve(listener *pipe.Listener) {
	for {
		if err := listener.Accept(); err != nil {
			listener.Disconnect()
			time.Sleep(100 * time.Millisecond)
			continue
		}
		reader := bufio.NewReaderSize(listener, 4*1024*1024)
		for {
			line, err := reader.ReadBytes('\n')
			if err != nil {
				break
			}
			var request pipe.Request
			var response pipe.Response
			if err := json.Unmarshal(line, &request); err != nil {
				response.Err = "bad request: " + err.Error()
			} else {
				response = answer(request)
			}
			encoded, _ := json.Marshal(response)
			if _, err := listener.Write(append(encoded, '\n')); err != nil {
				break
			}
		}
		listener.Disconnect()
	}
}

func answer(request pipe.Request) (response pipe.Response) {
	started := time.Now()
	response.ID = "r" + strconv.FormatInt(nextRequestID.Add(1), 10)
	defer func() {
		response.ElapsedMs = float64(time.Since(started).Microseconds()) / 1000
	}()

	if request.Via == "ext" {
		fields := strings.Fields(request.Body)
		if len(fields) == 0 {
			response.Err = "empty command"
			return response
		}
		// Refused here because they would block or kill the pipe goroutine
		// instead of exercising the engine's call path.
		if fields[0] == "sleep" || fields[0] == "panic" || fields[0] == "poll" {
			response.Err = fields[0] + " is only meaningful when SQF calls it"
			return response
		}
		response.Text = handle(fields[0], fields[1:], 1<<20)
		return response
	}

	waiter := make(chan sqfReply, 1)
	pendingMu.Lock()
	pending[response.ID] = waiter
	pendingMu.Unlock()
	defer func() {
		pendingMu.Lock()
		delete(pending, response.ID)
		pendingMu.Unlock()
	}()

	switch request.Via {
	case "cb":
		ret := fire("req", response.ID+"|"+request.Body)
		response.CallbackRet = &ret
		if ret < 0 {
			response.Err = "the engine did not accept the callback"
			return response
		}
	case "poll":
		select {
		case pollQueue <- queuedRequest{id: response.ID, body: request.Body}:
		default:
			response.Err = "poll queue full"
			return response
		}
	default:
		response.Err = "via must be cb, poll or ext"
		return response
	}

	timeout := time.Duration(request.TimeoutMs) * time.Millisecond
	if timeout <= 0 {
		timeout = 10 * time.Second
	}
	select {
	case reply := <-waiter:
		response.Text = reply.text
		response.Meta = reply.meta
	case <-time.After(timeout):
		response.Err = "no reply from SQF within " + timeout.String()
	}
	return response
}
