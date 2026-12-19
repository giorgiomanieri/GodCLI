package phones

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"
)

// Notifier sends the phones what needs the user: a permission to give, a
// question in the terminal, a finished answer.
type Notifier struct {
	svc    *Service
	vapid  *VAPID
	client *http.Client

	mu      sync.Mutex
	working map[string]time.Time // provider:session → since when it works
}

// NewNotifier returns a notifier that signs with vapid.
func NewNotifier(svc *Service, vapid *VAPID) *Notifier {
	return &Notifier{svc: svc, vapid: vapid, client: &http.Client{Timeout: 15 * time.Second}, working: map[string]time.Time{}}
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

var agentNames = map[string]string{"claude": "Claude", "codex": "Codex"}

func agent(p string) string {
	if n := agentNames[p]; n != "" {
		return n
	}
	return "GodCLI"
}

func cut(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > n {
		return string(r[:n-1]) + "…"
	}
	return s
}

// Run reads the chat's events from ch until it closes.
func (n *Notifier) Run(ch <-chan []byte) {
	for data := range ch {
		var e map[string]any
		if json.Unmarshal(data, &e) != nil {
			continue
		}
		if m, ok := n.message(e); ok {
			go n.Send(context.Background(), m)
		}
	}
}

// message turns a chat event into a notification, when it is worth one.
func (n *Notifier) message(e map[string]any) (Message, bool) {
	str := func(k string) string { s, _ := e[k].(string); return s }
	var m Message
	switch str("type") {
	case "permission":
		req, _ := e["request"].(map[string]any)
		provider, _ := req["provider"].(string)
		session, _ := req["sessionId"].(string)
		tool, _ := req["toolName"].(string)
		m.Title = agent(provider) + " chiede un permesso"
		m.Body = "Strumento: " + cut(tool, 80)
		if in, ok := req["input"].(map[string]any); ok {
			for _, k := range []string{"command", "file_path", "url", "description"} {
				if v, _ := in[k].(string); v != "" {
					m.Body = cut(tool+": "+v, 160)
					break
				}
			}
		}
		m.Data.Provider, m.Data.SessionID, m.Data.Tag = provider, session, provider+":"+session+":permission"
	case "permission_resolved":
		m.Type = "dismiss"
		m.Data.SessionID = str("sessionId")
		return m, m.Data.SessionID != ""
	case "attention":
		m.Title = agent(str("provider")) + " ha bisogno di te"
		m.Body = cut(str("reason"), 160)
		m.Data.Provider, m.Data.SessionID, m.Data.Tag = str("provider"), str("sessionId"), str("provider")+":"+str("sessionId")+":attention"
	case "activity":
		k := str("provider") + ":" + str("sessionId")
		n.mu.Lock()
		defer n.mu.Unlock()
		switch str("state") {
		case "working":
			if _, ok := n.working[k]; !ok {
				n.working[k] = time.Now()
			}
			return m, false
		case "idle":
			since, ok := n.working[k]
			delete(n.working, k)
			// Only a turn that took a while: a quick answer was read while it came.
			if !ok || time.Since(since) < 20*time.Second {
				return m, false
			}
			m.Title = agent(str("provider")) + " ha finito"
			m.Body = "La risposta è pronta."
			m.Data.Provider, m.Data.SessionID, m.Data.Tag = str("provider"), str("sessionId"), k+":turn"
		default:
			return m, false
		}
	default:
		return m, false
	}
	return m, true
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
