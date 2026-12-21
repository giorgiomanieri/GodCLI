package projshare

import (
	"context"
	"testing"
)

func TestAssetsAlwaysIsKeptPerProject(t *testing.T) {
	ctx := context.Background()
	a := newMachine(t, "pc-a")
	if err := a.svc.SetAssetsAlways(ctx, a.project, true); err == nil {
		t.Fatal("set on a project that is not shared")
	}
	if _, err := a.svc.SetEnabled(ctx, a.project, true); err != nil {
		t.Fatal(err)
	}
	if a.svc.AssetsAlways(ctx, a.project) {
		t.Fatal("always by default")
	}
	if err := a.svc.SetAssetsAlways(ctx, a.project, true); err != nil {
		t.Fatal(err)
	}
	if !a.svc.Status(ctx, a.project).AssetsAlways || !a.svc.Enabled(ctx, a.project) {
		t.Fatal("choice not kept")
	}
	if _, err := a.svc.SetEnabled(ctx, a.project, true); err != nil || !a.svc.AssetsAlways(ctx, a.project) {
		t.Fatal("sharing again lost the choice")
	}
}
