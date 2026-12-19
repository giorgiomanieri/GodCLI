package gitcli

import (
	"context"
	"strings"
	"testing"
	"time"
)

func TestClean(t *testing.T) {
	in := "fatal: unable to access 'https://user:ghp_abcdefghijklmnopqrstuvwxyz0123@github.com/o/r.git/': 403\n" +
		"remote: https://oauth2:glpat-ABCDEFGHIJKLMNOPQRST@gitlab.com/x and token github_pat_11ABCDEFGHIJKLMNOPQRSTUV_xyz"
	out := Clean(in)
	for _, secret := range []string{"ghp_", "glpat-", "github_pat_", "user:", "oauth2:"} {
		if strings.Contains(out, secret) {
			t.Fatalf("%q left in %q", secret, out)
		}
	}
	if !strings.Contains(out, "https://***@github.com/o/r.git/") {
		t.Fatalf("address lost: %q", out)
	}
	if got := Clean(strings.Repeat("x", 5000)); len(got) > 4010 {
		t.Fatalf("not cut: %d", len(got))
	}
}

func TestRun(t *testing.T) {
	if _, err := (&Git{}).Run(context.Background(), ".", Opts{}, "version"); err != ErrMissing {
		t.Fatalf("missing: %v", err)
	}
	g := Find()
	if !g.Available() {
		t.Skip("git not installed")
	}
	res, err := g.Run(context.Background(), t.TempDir(), Opts{}, "version")
	if err != nil || res.Code != 0 || !strings.HasPrefix(string(res.Stdout), "git version") {
		t.Fatalf("version: %+v %v", res, err)
	}
	_, err = g.Must(context.Background(), t.TempDir(), Opts{}, "rev-parse", "--show-toplevel")
	if ge, ok := err.(*Error); !ok || ge.Code == 0 || !strings.Contains(strings.ToLower(ge.Message), "not a git repository") {
		t.Fatalf("outside a repo: %v", err)
	}
	res, _ = g.Run(context.Background(), t.TempDir(), Opts{Limit: 5}, "version")
	if len(res.Stdout) != 5 || !res.Truncated {
		t.Fatalf("limit: %q %v", res.Stdout, res.Truncated)
	}
	res, err = g.Run(context.Background(), t.TempDir(), Opts{Stdin: []byte("a\x00b\x00"), Timeout: 10 * time.Second}, "hash-object", "--stdin")
	if err != nil || res.Code != 0 || len(strings.TrimSpace(string(res.Stdout))) < 40 {
		t.Fatalf("stdin: %+v %v", res, err)
	}
}
