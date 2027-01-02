package setup

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"
)

type computer struct {
	has   map[string]bool
	tries []string
	fail  int
}

func service(t *testing.T, dir string, c *computer) *Service {
	t.Helper()
	s := New(dir, nil)
	s.tools = nil
	for _, id := range []string{"git", "claude", "codex"} {
		s.tools = append(s.tools, tool{id, id, id, func() bool { return c.has[id] }})
	}
	s.waits = []time.Duration{time.Millisecond}
	s.run = func(_ context.Context, script string) error {
		c.tries = append(c.tries, script)
		if script == "claude" && c.fail > 0 {
			c.fail--
			return errors.New("no network")
		}
		c.has[script] = true
		return nil
	}
	return s
}

func TestInstallsOnlyWhatIsMissingAndTriesAgain(t *testing.T) {
	dir := t.TempDir()
	c := &computer{has: map[string]bool{"codex": true}, fail: 1}
	s := service(t, dir, c)
	changes := 0
	s.OnChange = func() { changes++ }
	s.Run(context.Background())
	if !slices.Equal(c.tries, []string{"git", "claude", "claude"}) {
		t.Fatalf("tries: %q", c.tries)
	}
	st := s.Status()
	if st.Running || len(st.Items) != 2 || st.Items[0].State != Done || st.Items[1].State != Done || changes == 0 {
		t.Fatalf("status: %+v, %d changes", st, changes)
	}

	// Removed by the person afterwards: not installed again.
	c.tries, c.has = nil, map[string]bool{}
	s = service(t, dir, c)
	s.Run(context.Background())
	if len(c.tries) != 0 || len(s.Status().Items) != 0 {
		t.Fatalf("installed again: %q", c.tries)
	}
}

func TestRetryAfterTheLastPause(t *testing.T) {
	c := &computer{has: map[string]bool{"git": true, "codex": true}, fail: 2}
	s := service(t, t.TempDir(), c)
	done := make(chan struct{})
	go func() { s.Run(context.Background()); close(done) }()
	for range 200 {
		if st := s.Status(); len(st.Items) == 1 && !st.Running && st.Items[0].State == Failed && st.Items[0].Error == "no network" {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	s.Retry()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatalf("not tried again: %+v", s.Status())
	}
}
