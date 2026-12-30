package controller

import (
	"context"
	"sync"
	"time"
)

// Controller is a thread-safe pause/resume concurrency gate tracking cumulative paused time.
type Controller struct {
	mu           sync.Mutex
	paused       bool
	pauseReason  string
	pauseStarted time.Time
	totalPaused  time.Duration
	resumeCh     chan struct{}
	onState      func(paused bool, reason string)
}

// New creates a Controller initially in running state.
func New() *Controller {
	return &Controller{}
}

// SetStateCallback registers a callback invoked whenever Stop/Start state changes.
func (c *Controller) SetStateCallback(fn func(paused bool, reason string)) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.onState = fn
}

// Stop (Pause) halts active workers at the next safe checkpoint boundary.
func (c *Controller) Stop(reason string) bool {
	c.mu.Lock()
	if c.paused {
		c.mu.Unlock()
		return false
	}
	c.paused = true
	if reason == "" {
		reason = "사용자 요청으로 일시정지됨 (STOP)"
	}
	c.pauseReason = reason
	c.pauseStarted = time.Now()
	c.resumeCh = make(chan struct{})
	cb := c.onState
	c.mu.Unlock()

	if cb != nil {
		cb(true, reason)
	}
	return true
}

// Start (Resume) unblocks all waiting workers.
func (c *Controller) Start() bool {
	c.mu.Lock()
	if !c.paused {
		c.mu.Unlock()
		return false
	}
	c.paused = false
	if !c.pauseStarted.IsZero() {
		c.totalPaused += time.Since(c.pauseStarted)
		c.pauseStarted = time.Time{}
	}
	c.pauseReason = ""
	ch := c.resumeCh
	c.resumeCh = nil
	cb := c.onState
	c.mu.Unlock()

	if ch != nil {
		close(ch)
	}
	if cb != nil {
		cb(false, "")
	}
	return true
}

// Toggle switches between Stop (paused) and Start (running). Returns the new paused state.
func (c *Controller) Toggle(reason string) bool {
	c.mu.Lock()
	currentlyPaused := c.paused
	c.mu.Unlock()
	if currentlyPaused {
		c.Start()
		return false
	}
	c.Stop(reason)
	return true
}

// IsPaused reports whether the gate is currently paused and why.
func (c *Controller) IsPaused() (bool, string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.paused, c.pauseReason
}

// TotalPausedDuration returns cumulative paused duration (used to exclude pauses from ETA).
func (c *Controller) TotalPausedDuration() time.Duration {
	c.mu.Lock()
	defer c.mu.Unlock()
	d := c.totalPaused
	if c.paused && !c.pauseStarted.IsZero() {
		d += time.Since(c.pauseStarted)
	}
	return d
}

// WaitIfPaused blocks until Start() is called or ctx is canceled.
func (c *Controller) WaitIfPaused(ctx context.Context) error {
	for {
		c.mu.Lock()
		if !c.paused {
			c.mu.Unlock()
			return ctx.Err()
		}
		ch := c.resumeCh
		c.mu.Unlock()

		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ch:
		}
	}
}
