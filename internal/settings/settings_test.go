package settings

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/giorgiomanieri/godcli/internal/auth"
	"github.com/giorgiomanieri/godcli/internal/store"
)

func patchOf(t *testing.T, s string) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal([]byte(s), &m); err != nil {
		t.Fatal(err)
	}
	return m
}

func TestDefaultMatchesTheContract(t *testing.T) {
	d := Default()
	if d.Appearance.Theme != "system" || d.Appearance.Palette != "violet" || d.Appearance.Accent != "" ||
		d.Appearance.UIFont != "system" || d.Appearance.MonoFont != "cascadia" || d.Appearance.TextSize != 14 ||
		d.Appearance.ChatWidth != "normal" || !d.Appearance.ShowUsage {
		t.Fatalf("appearance %+v", d.Appearance)
	}
	if d.Notifications != (Notifications{true, true, true, true, true, true}) {
		t.Fatalf("notifications %+v", d.Notifications)
	}
	if !d.Desktop.CloseToTray || d.Desktop.StartWithWindows {
		t.Fatalf("desktop %+v", d.Desktop)
	}
	if FromMap(nil) != d || Parse([]byte("not json")) != d {
		t.Fatal("empty or unreadable settings are not the default")
	}
	data, _ := json.Marshal(d)
	want := `{"appearance":{"theme":"system","palette":"violet","accent":"","uiFont":"system","monoFont":"cascadia","textSize":14,"chatWidth":"normal","showUsage":true},"notifications":{"desktop":true,"phone":true,"permission":true,"attention":true,"turnDone":true,"sound":true},"desktop":{"closeToTray":true,"startWithWindows":false}}`
	if string(data) != want {
		t.Fatalf("json %s", data)
	}
}

func TestMergeKeepsWhatThePatchLeavesOut(t *testing.T) {
	cur := Default()
	cur.Appearance.Palette = "sage"
	got := Merge(cur, patchOf(t, `{"appearance":{"theme":"dark","accent":"#AABBCC"},"notifications":{"sound":false}}`))
	if got.Appearance.Theme != "dark" || got.Appearance.Palette != "sage" || got.Appearance.Accent != "#aabbcc" {
		t.Fatalf("appearance %+v", got.Appearance)
	}
	if got.Notifications.Sound || !got.Notifications.Phone {
		t.Fatalf("notifications %+v", got.Notifications)
	}
}

func TestWrongValuesFallBackToTheDefault(t *testing.T) {
	cur := Default()
	cur.Appearance.Theme = "dark"
	cur.Appearance.TextSize = 17
	cur.Appearance.ChatWidth = "wide"
	got := Merge(cur, patchOf(t, `{"appearance":{"theme":"purple","textSize":40,"accent":"red","uiFont":3,"chatWidth":null},
		"notifications":{"phone":"no"},"desktop":"yes","unknown":{"x":1}}`))
	if got.Appearance.Theme != "system" || got.Appearance.TextSize != 14 || got.Appearance.Accent != "" ||
		got.Appearance.UIFont != "system" || got.Appearance.ChatWidth != "normal" {
		t.Fatalf("appearance %+v", got.Appearance)
	}
	if !got.Notifications.Phone || got.Desktop != Default().Desktop {
		t.Fatalf("%+v", got)
	}
	for _, size := range []string{"12", "19", "15.5"} {
		if s := Merge(Default(), patchOf(t, `{"appearance":{"textSize":`+size+`}}`)); s.Appearance.TextSize != 14 {
			t.Fatalf("text size %s kept: %d", size, s.Appearance.TextSize)
		}
	}
	if s := Merge(Default(), patchOf(t, `{"appearance":{"textSize":18}}`)); s.Appearance.TextSize != 18 {
		t.Fatalf("text size 18 refused")
	}
}

func TestWants(t *testing.T) {
	n := Notifications{Permission: true, TurnDone: false, Attention: true}
	if !n.Wants(KindPermission) || n.Wants(KindTurnDone) || !n.Wants(KindAttention) || n.Wants("other") {
		t.Fatal("wants")
	}
}

func TestStore(t *testing.T) {
	db, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	s := NewStore(db)
	ctx := context.Background()
	if s.Owner(ctx) != Default() {
		t.Fatal("owner without a user")
	}
	if _, err := s.UpdateOwner(ctx, map[string]any{}); err != ErrNoUser {
		t.Fatalf("update without a user: %v", err)
	}
	u, err := auth.New(db).Register(ctx, "owner", "a long password")
	if err != nil {
		t.Fatal(err)
	}
	var changes int
	s.OnChange = func(old, next Settings) { changes++ }
	got, err := s.Update(ctx, u.ID, patchOf(t, `{"desktop":{"startWithWindows":true}}`))
	if err != nil || !got.Desktop.StartWithWindows {
		t.Fatalf("update: %v %+v", err, got)
	}
	if _, err := s.Update(ctx, u.ID, patchOf(t, `{"desktop":{"startWithWindows":true}}`)); err != nil || changes != 1 {
		t.Fatalf("same value again: %v, %d changes", err, changes)
	}
	if again, _ := s.Get(ctx, u.ID); again != got || s.Owner(ctx) != got {
		t.Fatal("not saved")
	}
}
