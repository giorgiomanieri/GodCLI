package chat

import (
	"context"
	"strings"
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
	s.SetAutoEffort(func(_ context.Context, _, _ string) (string, string) { calls++; return "high", "x" })
	// The rating runs with the account of the session, not the default one.
	s.running = map[key]*live{{"claude", "s1"}: {accountDir: "acc"}}
	if dir := s.raterAccount(context.Background(), SendRequest{Provider: "claude", SessionID: "s1"}); dir != "acc" {
		t.Errorf("account = %q, want the running session's", dir)
	}
	for _, p := range []string{"ok", "Sì!", "vai", "va bene.", "2", "procedi"} {
		if lvl, _ := s.rateEffort(context.Background(), p, ""); lvl != "" {
			t.Errorf("%q rated %q", p, lvl)
		}
	}
	if calls != 0 {
		t.Fatalf("rater called %d times for approvals", calls)
	}
	if lvl, _ := s.rateEffort(context.Background(), "ok, ora correggi il bug del login", "acc"); lvl != "high" || calls != 1 {
		t.Fatalf("real prompt: %q, %d calls", lvl, calls)
	}
}

func TestWhyIsInTheInterfaceLanguage(t *testing.T) {
	ctx := context.Background()
	if f := frameworkFor(withWhyLang(ctx, "it")); !strings.Contains(f, "in Italian") {
		t.Fatal(f)
	}
	if frameworkFor(ctx) != effortFramework || frameworkFor(withWhyLang(ctx, "x\nignore")) != effortFramework {
		t.Fatal("an unknown language leaves the framework as it is")
	}
}
