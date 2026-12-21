package chat

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestWithinBudgetQuick(t *testing.T) {
	id, err := withinBudget(context.Background(), time.Second, func(context.Context) (string, error) { return "a", nil }, nil)
	if id != "a" || err != nil {
		t.Fatalf("%q %v", id, err)
	}
	want := errors.New("boom")
	if _, err := withinBudget(context.Background(), time.Second, func(context.Context) (string, error) { return "", want }, nil); err != want {
		t.Fatalf("error: %v", err)
	}
}

func TestWithinBudgetNoBudgetUsesCtx(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := withinBudget(ctx, 0, func(c context.Context) (string, error) { return "", c.Err() }, nil)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("no budget should run in ctx: %v", err)
	}
}

func TestWithinBudgetLate(t *testing.T) {
	release := make(chan struct{})
	late := make(chan string, 1)
	ctx, cancel := context.WithCancel(context.Background())
	start := func(c context.Context) (string, error) {
		<-release
		if c.Err() != nil {
			return "", c.Err() // the caller's cancel must not reach the start
		}
		return "late-id", nil
	}
	id, err := withinBudget(ctx, 50*time.Millisecond, start, func(id string) { late <- id })
	if id != "" || !errors.Is(err, ErrStarting) {
		t.Fatalf("past the budget: %q %v", id, err)
	}
	cancel()
	close(release)
	select {
	case got := <-late:
		if got != "late-id" {
			t.Fatalf("late id %q", got)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("onLate never called")
	}
}

func TestWithinBudgetCallerGone(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	release := make(chan struct{})
	defer close(release)
	go func() { time.Sleep(20 * time.Millisecond); cancel() }()
	_, err := withinBudget(ctx, time.Minute, func(context.Context) (string, error) { <-release; return "x", nil }, nil)
	if !errors.Is(err, ErrStarting) {
		t.Fatalf("a gone caller should get ErrStarting: %v", err)
	}
}
