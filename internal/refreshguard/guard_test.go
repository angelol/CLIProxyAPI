package refreshguard

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestWakeGateDefersMaintenanceAndUnstableNetwork(t *testing.T) {
	var gate wakeGate
	now := time.Unix(1000, 0)
	active := powerState{awake: true, networkReady: true, epoch: "wake-1"}
	if gate.check(now, active) == nil {
		t.Fatal("must settle on first observation")
	}
	if err := gate.check(now.Add(settleTime), active); err != nil {
		t.Fatal(err)
	}
	for _, state := range []powerState{
		{networkReady: true, epoch: "wake-1"},
		{awake: true, epoch: "wake-1"},
		{awake: true, networkReady: true, epoch: "wake-2"},
	} {
		now = now.Add(time.Minute)
		if gate.check(now, state) == nil {
			t.Fatal("unsafe wake admitted")
		}
		active.epoch = state.epoch
		if gate.check(now, active) == nil {
			t.Fatal("must settle after connectivity or wake change")
		}
		if err := gate.check(now.Add(settleTime), active); err != nil {
			t.Fatal(err)
		}
	}
}

func TestProtectorRechecksAfterAcquiringAndReleases(t *testing.T) {
	now := time.Unix(1000, 0)
	state := powerState{awake: true, networkReady: true, epoch: "one"}
	acquired, released := 0, 0
	p := protector{now: func() time.Time { return now }, state: func() (powerState, error) { return state, nil }}
	p.acquire = func() (func(), error) { acquired++; return func() { released++ }, nil }
	if _, err := p.begin(context.Background()); err == nil || acquired != 0 {
		t.Fatal("did not defer settling")
	}
	now = now.Add(settleTime)
	release, err := p.begin(context.Background())
	if err != nil || released != 0 {
		t.Fatalf("assertion should remain held: %v", err)
	}
	release()
	if released != 1 {
		t.Fatal("assertion not released")
	}
	p.acquire = func() (func(), error) { state.awake = false; return func() { released++ }, nil }
	if _, err = p.begin(context.Background()); err == nil || released != 2 {
		t.Fatal("sleep admission race not closed")
	}
}

func TestProtectorFailsClosedAndHonorsCancellation(t *testing.T) {
	p := protector{now: time.Now, state: func() (powerState, error) { return powerState{}, errors.New("unavailable") }}
	if _, err := p.begin(context.Background()); err == nil {
		t.Fatal("unknown power state admitted")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := p.begin(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("got %v", err)
	}
}
