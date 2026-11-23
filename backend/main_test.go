package main

import (
	"context"
	"testing"
	"time"
)

// A step that completes normally must run and shutdownStep must return once
// it finishes.
func TestShutdownStep_RunsStepAndReturnsOnCompletion(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	ran := make(chan struct{})
	shutdownStep(ctx, "test-step", func() { close(ran) })

	select {
	case <-ran:
	case <-time.After(2 * time.Second):
		t.Fatal("step did not run")
	}
}

// A wedged step (one that ignores the deadline) must not block shutdown:
// shutdownStep returns when the overall deadline passes, and a subsequent
// step is skipped entirely.
func TestShutdownStep_BoundedByOverallDeadline(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()

	// Never completes — models a wedged integration. The goroutine leaks
	// until the test binary exits, which is acceptable in a unit test.
	shutdownStep(ctx, "wedged-step", func() {
		<-make(chan struct{})
	})

	if ctx.Err() == nil {
		t.Fatal("expected the overall deadline to have passed")
	}

	secondRan := make(chan struct{})
	start := time.Now()
	shutdownStep(ctx, "second-step", func() { close(secondRan) })

	if got := time.Since(start); got > 2*time.Second {
		t.Fatalf("second step took %v; expected to be skipped quickly", got)
	}
	select {
	case <-secondRan:
		t.Fatal("second step ran even though the deadline had already passed")
	case <-time.After(100 * time.Millisecond):
	}
}
