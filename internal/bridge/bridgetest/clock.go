package bridgetest

import (
	"context"
	"sync"
	"time"
)

type Clock struct {
	mu     sync.Mutex
	now    time.Time
	timers map[*timer]bool
}

type timer struct {
	at     time.Time
	cancel context.CancelFunc
}

func NewClock() *Clock {
	return &Clock{now: time.Unix(0, 0), timers: make(map[*timer]bool)}
}

func (c *Clock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *Clock) WithTimeout(parent context.Context, delay time.Duration) (context.Context, context.CancelFunc) {
	ctx, cancel := context.WithCancel(parent)
	c.mu.Lock()
	t := &timer{at: c.now.Add(delay), cancel: cancel}
	c.timers[t] = true
	c.mu.Unlock()
	return ctx, func() {
		c.mu.Lock()
		delete(c.timers, t)
		c.mu.Unlock()
		cancel()
	}
}

func (c *Clock) Advance(delta time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(delta)
	for t := range c.timers {
		if !t.at.After(c.now) {
			delete(c.timers, t)
			t.cancel()
		}
	}
}
