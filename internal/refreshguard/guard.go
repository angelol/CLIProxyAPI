// Package refreshguard protects rotating OAuth exchanges across sleep transitions.
package refreshguard

import (
	"context"
	"fmt"
	"sync"
	"time"
)

const settleTime = 30 * time.Second

// DeferredError means no refresh request was sent. The scheduler may retry later.
type DeferredError struct{ Reason string }

func (e *DeferredError) Error() string              { return "token refresh deferred: " + e.Reason }
func (e *DeferredError) RetryAfter() *time.Duration { d := settleTime; return &d }

type powerState struct {
	awake, networkReady bool
	epoch               string
}

type wakeGate struct {
	mu      sync.Mutex
	last    time.Time
	epoch   string
	readyAt time.Time
}

func (g *wakeGate) check(now time.Time, state powerState) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	gap := !g.last.IsZero() && now.Round(0).Sub(g.last.Round(0))-now.Sub(g.last) > 5*time.Second
	changed := g.last.IsZero() || state.epoch != g.epoch || gap
	g.last, g.epoch = now, state.epoch
	if !state.awake || !state.networkReady {
		g.readyAt = time.Time{}
		return &DeferredError{Reason: "waiting for a full wake and network connectivity"}
	}
	if changed || g.readyAt.IsZero() {
		g.readyAt = now.Add(settleTime)
	}
	if now.Before(g.readyAt) {
		return &DeferredError{Reason: "waiting for the network to settle after wake"}
	}
	return nil
}

type protector struct {
	gate    wakeGate
	state   func() (powerState, error)
	acquire func() (func(), error)
	now     func() time.Time
}

func (p *protector) begin(ctx context.Context) (func(), error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	state, err := p.state()
	if err != nil {
		return nil, &DeferredError{Reason: "power state unavailable"}
	}
	if err = p.gate.check(p.now(), state); err != nil {
		return nil, err
	}
	release, err := p.acquire()
	if err != nil {
		return nil, &DeferredError{Reason: "could not protect credential exchange from idle sleep"}
	}
	// Recheck after acquiring the assertion to close the admission/sleep race.
	state, err = p.state()
	if err == nil {
		err = p.gate.check(p.now(), state)
	}
	if err == nil {
		err = ctx.Err()
	}
	if err != nil {
		release()
		return nil, fmt.Errorf("refresh protection: %w", err)
	}
	return release, nil
}
