package server

import "testing"

func TestValidRowKey(t *testing.T) {
	for k, want := range map[string]bool{"project:d:\\pianeta": true, "session:claude:abc": true, "worktree:d:\\x": true, "project:": false, "other:x": false, "": false} {
		if validRowKey(k) != want {
			t.Errorf("%q: want %v", k, want)
		}
	}
}
