package chat

import (
	"context"
	"testing"

	"github.com/giorgiomanieri/godcli/internal/terminals"
)

func TestParseEffort(t *testing.T) {
	for in, want := range map[string]string{
		`{"level":"high","why":"money"}`:                "high",
		"Sure.\n{\"level\": \"XHigh\", \"why\": \"x\"}": "xhigh",
		`{"level":"huge"}`:                              "",
		`no json`:                                       "",
	} {
		if got, _ := parseEffort([]byte(in)); got != want {
			t.Errorf("%q: %q", in, got)
		}
	}
}

func TestRateEffortSkipsApprovals(t *testing.T) {
	s := New(Config{Terminals: terminals.NewManager()})
	calls := 0
	s.SetAutoEffort(func(context.Context, string) (string, string) { calls++; return "high", "x" })
	for _, p := range []string{"ok", "Sì!", "vai", "va bene.", "2", "procedi"} {
		if lvl, _ := s.rateEffort(context.Background(), p); lvl != "" {
			t.Errorf("%q rated %q", p, lvl)
		}
	}
	if calls != 0 {
		t.Fatalf("rater called %d times for approvals", calls)
	}
	if lvl, _ := s.rateEffort(context.Background(), "ok, ora correggi il bug del login"); lvl != "high" || calls != 1 {
		t.Fatalf("real prompt: %q, %d calls", lvl, calls)
	}
}
