package dbwatch

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"
)

func TestExitsAfterConsecutiveFailures(t *testing.T) {
	exited := make(chan struct{})
	go Run(context.Background(), func(context.Context) error { return errors.New("down") },
		Config{Interval: time.Millisecond, Failures: 3, Exit: func() { close(exited) }})
	select {
	case <-exited:
	case <-time.After(2 * time.Second):
		t.Fatal("did not exit")
	}
}

func TestRecoveryResetsTheCount(t *testing.T) {
	var n atomic.Int32
	var exits atomic.Int32
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		Run(ctx, func(context.Context) error {
			// fail, fail, ok, repeating: never three in a row
			if n.Add(1)%3 == 0 {
				return nil
			}
			return errors.New("down")
		}, Config{Interval: time.Millisecond, Failures: 3, Exit: func() { exits.Add(1) }})
		close(done)
	}()
	time.Sleep(100 * time.Millisecond)
	cancel()
	<-done
	if exits.Load() != 0 {
		t.Fatal("exited despite recoveries")
	}
}

func TestSlowPingCountsAsFailure(t *testing.T) {
	exited := make(chan struct{})
	go Run(context.Background(), func(ctx context.Context) error { <-ctx.Done(); return ctx.Err() },
		Config{Interval: time.Millisecond, Timeout: 5 * time.Millisecond, Failures: 2, Exit: func() { close(exited) }})
	select {
	case <-exited:
	case <-time.After(2 * time.Second):
		t.Fatal("did not exit")
	}
}
