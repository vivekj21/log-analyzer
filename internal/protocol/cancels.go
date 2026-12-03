package protocol

import (
	"context"

	"k8s-log-analyzer/internal/ttlmap"
)

// Cancels gives every investigation its own context, shared by the agents that work on it.
// When an investigation is stopped (timeout, error, shutdown) the context ends, so a model
// request or a kubectl call that is already running is interrupted instead of finishing in the
// background, and queued messages for that investigation are dropped instead of being worked on.
//
// A nil *Cancels is allowed: every method then does nothing and Context returns its parent.
type Cancels struct {
	m *ttlmap.Map[*cancelEntry]
}

type cancelEntry struct {
	ctx    context.Context
	cancel context.CancelFunc
}

func NewCancels() *Cancels {
	return &Cancels{m: ttlmap.New[*cancelEntry](ttlmap.DefaultTTL)}
}

func (c *Cancels) entry(parent context.Context, id string) *cancelEntry {
	ctx, cancel := context.WithCancel(parent)
	e := c.m.GetOrSet(id, &cancelEntry{ctx: ctx, cancel: cancel})
	if e.ctx != ctx {
		cancel() // another agent created it first; release the spare
	}
	return e
}

// Context returns the investigation's context. It ends when parent ends or when the
// investigation is stopped. Every agent that asks for the same id gets the same context.
func (c *Cancels) Context(parent context.Context, id string) context.Context {
	if c == nil || id == "" {
		return parent
	}
	return c.entry(parent, id).ctx
}

// Cancel stops the investigation. The stopped state is remembered for a while, so a message
// for it that is still queued sees a finished context and is skipped.
func (c *Cancels) Cancel(id string) {
	if c == nil || id == "" {
		return
	}
	c.entry(context.Background(), id).cancel()
}

// Forget releases the investigation's context when it ends normally.
func (c *Cancels) Forget(id string) {
	if c == nil || id == "" {
		return
	}
	if e, ok := c.m.Get(id); ok {
		e.cancel()
	}
	c.m.Delete(id)
}
