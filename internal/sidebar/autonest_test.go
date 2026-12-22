package sidebar

import (
	"context"
	"testing"
)

func TestAutoNestOnlyOnce(t *testing.T) {
	ctx := context.Background()
	s, _ := newStore(t, "a", "b", "c")
	if did, err := s.AutoNest(ctx, ref("b"), ref("a")); err != nil || !did {
		t.Fatalf("first = %v %v", did, err)
	}
	// Taken out by the person: it stays out.
	if err := s.Unnest(ctx, ref("b")); err != nil {
		t.Fatal(err)
	}
	if did, err := s.AutoNest(ctx, ref("b"), ref("a")); err != nil || did {
		t.Fatalf("again = %v %v", did, err)
	}
	// Already under another: not moved.
	if err := s.SetParent(ctx, ref("c"), ref("b")); err != nil {
		t.Fatal(err)
	}
	if did, _ := s.AutoNest(ctx, ref("c"), ref("a")); did {
		t.Fatal("moved a session the person had nested")
	}
}
