package phones

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"time"

	"github.com/giorgiomanieri/godcli/internal/notify"
	"github.com/giorgiomanieri/godcli/internal/settings"
)

// Notifier sends the phones what needs the user: a permission to give, a
// question in the terminal, a finished answer.
type Notifier struct {
	svc    *Service
	vapid  *VAPID
	client *http.Client

	tracker *notify.Tracker
	// Prefs, when set, returns the user's notification settings.
	Prefs func() settings.Notifications
}

// NewNotifier returns a notifier that signs with vapid.
func NewNotifier(svc *Service, vapid *VAPID) *Notifier {
	return &Notifier{svc: svc, vapid: vapid, client: &http.Client{Timeout: 15 * time.Second}, tracker: notify.NewTracker()}
}

// Message is one notification.
type Message struct {
	Title string `json:"title,omitempty"`
	Body  string `json:"body,omitempty"`
	Type  string `json:"type,omitempty"`
	Data  struct {
		SessionID string `json:"sessionId,omitempty"`
		Provider  string `json:"provider,omitempty"`
		Tag       string `json:"tag,omitempty"`
	} `json:"data"`
}

// messageFor is the phone's payload for a notification.
func messageFor(n notify.Note) Message {
	var m Message
	if n.Kind == notify.Dismiss {
		m.Type = "dismiss"
		m.Data.SessionID = n.SessionID
		return m
	}
	m.Title, m.Body = n.Title, n.Body
	m.Data.Provider, m.Data.SessionID, m.Data.Tag = n.Provider, n.SessionID, n.Tag
	return m
}

// wants reports whether the user wants this notification on the phones.
func (n *Notifier) wants(note notify.Note) bool {
	if note.Kind == notify.Dismiss || n.Prefs == nil {
		return true
	}
	p := n.Prefs()
	return p.Phone && p.Wants(note.Kind)
}

// Run reads the chat's events from ch until it closes.
func (n *Notifier) Run(ch <-chan []byte) {
	for data := range ch {
		if note, ok := n.tracker.FromJSON(data); ok && n.wants(note) {
			go n.Send(context.Background(), messageFor(note))
		}
	}
}

// Send delivers a notification to every phone that receives them; it returns how many got it.
func (n *Notifier) Send(ctx context.Context, m Message) int {
	payload, err := json.Marshal(m)
	if err != nil {
		return 0
	}
	targets, err := n.svc.targets(ctx)
	if err != nil {
		return 0
	}
	sent := 0
	for _, t := range targets {
		if m.Type == "dismiss" && !t.canDismiss {
			continue
		}
		ttl := 12 * time.Hour
		if m.Type == "dismiss" {
			ttl = time.Hour
		}
		switch err := n.vapid.Push(ctx, n.client, t.sub, payload, ttl); {
		case err == nil:
			sent++
		case err == ErrGone:
			n.svc.dropPush(ctx, t.id)
		default:
			slog.Warn("phone notification failed", "error", err)
		}
	}
	return sent
}
