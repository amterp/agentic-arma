package transport

import (
	"context"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

const ConnectionLimit = 35 * time.Second
const CallbackFunction = "wake"

type Timeout func(context.Context, time.Duration) (context.Context, context.CancelFunc)

type Extension struct {
	mu          sync.Mutex
	generation  string
	next        uint64
	pending     *request
	withTimeout Timeout
	callback    func()
}

type request struct {
	ctx        context.Context
	ticket     string
	connection string
	body       []byte
	offset     int
	claimed    bool
	replied    bool
	reply      chan []byte
}

func NewExtension(generation string, timeout Timeout, callback func()) *Extension {
	return &Extension{generation: generation, withTimeout: timeout, callback: callback}
}

func (e *Extension) Generation() string { return e.generation }

func (e *Extension) Serve(parent context.Context, conn Conn) {
	ctx, cancel := e.withTimeout(parent, ConnectionLimit)
	frames := make(chan []byte)
	readerDone := make(chan struct{})
	go func() {
		defer close(readerDone)
		defer cancel()
		defer func() { _ = recover() }()
		for {
			body, err := ReadFrame(ctx, conn)
			if err != nil {
				return
			}
			select {
			case frames <- body:
			case <-ctx.Done():
				return
			}
		}
	}()
	defer func() {
		cancel()
		<-readerDone
		_ = conn.Close()
	}()

	connection := e.issue()
	for {
		select {
		case <-ctx.Done():
			return
		case body := <-frames:
			if !e.exchange(ctx, conn, connection, body) {
				return
			}
		}
	}
}

func (e *Extension) issue() string {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.next++
	return strconv.FormatUint(e.next, 10)
}

func (e *Extension) exchange(ctx context.Context, conn Conn, connection string, body []byte) bool {
	req := &request{
		ctx: ctx, ticket: e.issue(), connection: connection, body: body,
		reply: make(chan []byte, 1),
	}
	e.mu.Lock()
	e.pending = req
	e.mu.Unlock()
	defer func() {
		e.mu.Lock()
		if e.pending == req {
			e.pending = nil
		}
		e.mu.Unlock()
	}()

	e.callback()
	select {
	case reply := <-req.reply:
		return WriteFrame(ctx, conn, reply) == nil
	case <-ctx.Done():
		return false
	}
}

// Call is the byte-moving part of RVExtensionArgs. The engine gives outputBytes
// including space for a terminating NUL.
func (e *Extension) Call(command string, args []string, outputBytes int) (string, bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	req := e.pending
	if req == nil || req.ctx.Err() != nil {
		return "", command == "poll" && len(args) == 0
	}
	switch command {
	case "poll":
		if len(args) == 0 {
			return req.poll(outputBytes), true
		}
	case "claim":
		if len(args) == 1 && req.ticket == args[0] && req.body == nil && !req.claimed {
			req.claimed = true
			return "", true
		}
	case "reply":
		if len(args) == 2 && req.ticket == args[0] && req.body == nil && !req.replied {
			body := []byte(args[1])
			if ValidateBody(body) == nil {
				req.replied = true
				req.reply <- body
				return "", true
			}
		}
	}
	return "", false
}

func (r *request) poll(outputBytes int) string {
	if r.body == nil {
		return ""
	}
	prefix := r.ticket + ":" + r.connection + ":"
	maxChunkBytes := outputBytes - len(prefix) - 4 // two flags, colon, NUL
	if maxChunkBytes <= 0 {
		return ""
	}
	body := r.body[r.offset:]
	first := "0"
	if r.offset == 0 {
		first = "1"
	}
	if len(body) <= maxChunkBytes {
		last := prefix + first + "1:" + string(body)
		r.body = nil
		return last
	}
	for maxChunkBytes > 0 && !utf8.RuneStart(body[maxChunkBytes]) {
		maxChunkBytes--
	}
	if maxChunkBytes == 0 {
		return ""
	}
	r.offset += maxChunkBytes
	return prefix + first + "0:" + string(body[:maxChunkBytes])
}

func UnquoteArgument(arg string) (string, bool) {
	if len(arg) < 2 || arg[0] != '"' || arg[len(arg)-1] != '"' {
		return "", false
	}
	return strings.ReplaceAll(arg[1:len(arg)-1], `""`, `"`), true
}
