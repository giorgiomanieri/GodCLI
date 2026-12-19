package terminals

import (
	"runtime"
	"slices"
	"testing"
)

func TestMergeEnvLastWins(t *testing.T) {
	base := []string{"PATH=/bin", "CLAUDE_CONFIG_DIR=/home/u/.claude", "HOME=/home/u"}
	extra := []string{"CLAUDE_CONFIG_DIR=/profiles/work", "NEW=1", "NEW=2"}
	got := mergeEnv(base, extra)
	want := []string{"PATH=/bin", "CLAUDE_CONFIG_DIR=/profiles/work", "HOME=/home/u", "NEW=2"}
	if !slices.Equal(got, want) {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestMergeEnvCaseOnWindows(t *testing.T) {
	got := mergeEnv([]string{"Codex_Home=C:\\old", "Path=C:\\bin"}, []string{"CODEX_HOME=C:\\new"})
	if runtime.GOOS == "windows" {
		if !slices.Equal(got, []string{"CODEX_HOME=C:\\new", "Path=C:\\bin"}) {
			t.Fatalf("windows: got %q", got)
		}
		return
	}
	if len(got) != 3 {
		t.Fatalf("case-sensitive systems keep both names: %q", got)
	}
}

func TestMergeEnvSkipsMalformedAndDriveDirs(t *testing.T) {
	got := mergeEnv([]string{"=C:=C:\\x", "junk", "A=1"}, []string{"=C:=C:\\y", "A=2"})
	if !slices.Equal(got, []string{"=C:=C:\\y", "A=2"}) {
		t.Fatalf("got %q", got)
	}
}

func TestMergeEnvEmptyExtra(t *testing.T) {
	base := []string{"A=1", "B=2"}
	if got := mergeEnv(base, nil); !slices.Equal(got, base) {
		t.Fatalf("got %q", got)
	}
}
