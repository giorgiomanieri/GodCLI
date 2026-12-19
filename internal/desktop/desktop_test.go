package desktop

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/giorgiomanieri/godcli/internal/notify"
	"github.com/giorgiomanieri/godcli/internal/settings"
)

type fakeTray struct {
	front bool
	got   []notify.Note
	sound []bool
}

func (f *fakeTray) Foreground() bool { return f.front }
func (f *fakeTray) Notify(n notify.Note, sound bool) {
	f.got = append(f.got, n)
	f.sound = append(f.sound, sound)
}

func TestNotifierHonoursSettingsAndForeground(t *testing.T) {
	tray := &fakeTray{}
	prefs := settings.Default().Notifications
	n := NewNotifier(tray, func() settings.Notifications { return prefs })
	perm := notify.Note{Kind: notify.Permission, Title: "t", SessionID: "s"}
	n.handle(perm)
	if len(tray.got) != 1 || !tray.sound[0] {
		t.Fatalf("not shown: %+v", tray.got)
	}
	tray.front = true
	n.handle(perm)
	tray.front = false
	prefs.Permission = false
	n.handle(perm)
	prefs.Permission, prefs.Desktop = true, false
	n.handle(perm)
	if len(tray.got) != 1 {
		t.Fatalf("shown in front, or against the settings: %d", len(tray.got))
	}
	prefs.Desktop, prefs.Sound = true, false
	n.handle(notify.Note{Kind: notify.Attention})
	if len(tray.got) != 2 || tray.sound[1] {
		t.Fatalf("sound off: %+v", tray.sound)
	}
	ch := make(chan []byte, 2)
	ch <- []byte(`{"type":"permission_resolved","sessionId":"s"}`)
	ch <- []byte(`{"type":"attention","provider":"claude","sessionId":"s9","reason":"x"}`)
	close(ch)
	n.Run(ch)
	if len(tray.got) != 3 || tray.got[2].SessionID != "s9" {
		t.Fatalf("run: %+v", tray.got)
	}
}

func TestReveal(t *testing.T) {
	s := &Service{available: false}
	if err := s.Reveal(os.TempDir()); err != ErrUnavailable {
		t.Fatalf("unavailable: %v", err)
	}
	s.available = true
	if err := s.Reveal("relative/path"); err != ErrBadPath {
		t.Fatalf("relative: %v", err)
	}
	if err := s.Reveal(filepath.Join(t.TempDir(), "missing")); err != ErrNotFound {
		t.Fatalf("missing: %v", err)
	}
}
