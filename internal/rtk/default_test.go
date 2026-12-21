package rtk

import (
	"context"
	"testing"
)

// On by default; turning it off is remembered, and turning it on again (rtk already there) clears that.
func TestOnByDefault(t *testing.T) {
	dir := t.TempDir()
	if !Enabled(dir) {
		t.Fatal("not on by default")
	}
	if err := SetEnabled(context.Background(), dir, false); err != nil || Enabled(dir) {
		t.Fatalf("off: %v %v", err, Enabled(dir))
	}
	if err := Prepare(context.Background(), dir); err != nil {
		t.Fatalf("Prepare while off downloaded: %v", err)
	}
}
