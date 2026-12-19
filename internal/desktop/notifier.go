package desktop

import (
	"sync"

	"github.com/giorgiomanieri/godcli/internal/notify"
	"github.com/giorgiomanieri/godcli/internal/settings"
)

// Tray shows notifications from the tray icon.
type Tray interface {
	// Foreground reports whether the GodCLI window is in front.
	Foreground() bool
	// Notify shows a notification; a click on it opens its session.
	Notify(n notify.Note, sound bool)
}

// Notifier shows Windows notifications for the chat's events, as the phone
// notifier sends them to the phones, while the window is not in front.
type Notifier struct {
	tray    Tray
	prefs   func() settings.Notifications
	tracker *notify.Tracker
}

// NewNotifier returns a notifier that shows through tray and reads the user's choices from prefs.
func NewNotifier(tray Tray, prefs func() settings.Notifications) *Notifier {
	return &Notifier{tray: tray, prefs: prefs, tracker: notify.NewTracker()}
}

// Run reads the chat's events from ch until it closes.
func (n *Notifier) Run(ch <-chan []byte) {
	var mu sync.Mutex
	for data := range ch {
		note, ok := n.tracker.FromJSON(data)
		if !ok || note.Kind == notify.Dismiss {
			continue
		}
		mu.Lock()
		n.handle(note)
		mu.Unlock()
	}
}

func (n *Notifier) handle(note notify.Note) {
	p := settings.Default().Notifications
	if n.prefs != nil {
		p = n.prefs()
	}
	if !p.Desktop || !p.Wants(note.Kind) || n.tray.Foreground() {
		return
	}
	n.tray.Notify(note, p.Sound)
}
