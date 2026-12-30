// Package notify turns the chat's events into notifications: what the phone
// and the Windows notifiers both show.
package notify

import (
	"encoding/json"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Kinds of notification; the first three match the switches in settings.Notifications.
const (
	Permission = "permission"
	Attention  = "attention"
	TurnDone   = "turnDone"
	// Dismiss withdraws a permission notification that was answered elsewhere.
	Dismiss = "dismiss"
)

// TurnThreshold is how long a turn must take for its end to be worth a notification.
const TurnThreshold = 20 * time.Second

// Note is one notification.
type Note struct {
	Kind      string
	Title     string
	Body      string
	Provider  string
	SessionID string
	Tag       string
}

// Tracker reads the chat's events in order; it remembers since when each
// session works, to notify only the turns that took a while.
type Tracker struct {
	mu      sync.Mutex
	working map[string]time.Time // provider:session → since when it works
	now     func() time.Time
}

// NewTracker returns an empty tracker.
func NewTracker() *Tracker { return &Tracker{working: map[string]time.Time{}, now: time.Now} }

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

// firstQuestion is the first question of an AskUserQuestion input, its header and how many more follow.
func firstQuestion(in map[string]any) (question, header string, more int) {
	list, _ := in["questions"].([]any)
	if len(list) == 0 {
		return "", "", 0
	}
	q, _ := list[0].(map[string]any)
	question, _ = q["question"].(string)
	header, _ = q["header"].(string)
	return question, header, len(list) - 1
}

// FromJSON is Note for an encoded event, as the Bus sends them.
func (t *Tracker) FromJSON(data []byte) (Note, bool) {
	var e map[string]any
	if json.Unmarshal(data, &e) != nil {
		return Note{}, false
	}
	return t.Note(e)
}

// Note turns a chat event into a notification, when it is worth one.
func (t *Tracker) Note(e map[string]any) (Note, bool) {
	str := func(k string) string { s, _ := e[k].(string); return s }
	var n Note
	switch str("type") {
	case "permission":
		if again, _ := e["again"].(bool); again {
			return n, false
		}
		req, _ := e["request"].(map[string]any)
		provider, _ := req["provider"].(string)
		session, _ := req["sessionId"].(string)
		tool, _ := req["toolName"].(string)
		n.Kind = Permission
		n.Title = agent(provider) + " chiede un permesso"
		n.Body = "Strumento: " + cut(tool, 80)
		in, _ := req["input"].(map[string]any)
		if q, header, more := firstQuestion(in); tool == "AskUserQuestion" && q != "" {
			// A question: its words are the notification, its short label in the title.
			n.Title = agent(provider) + " ti chiede"
			if header != "" {
				n.Title += ": " + cut(header, 40)
			}
			n.Body = cut(q, 160)
			if more > 0 {
				n.Body = cut(q, 140) + " (+" + strconv.Itoa(more) + ")"
			}
		} else if in != nil {
			for _, k := range []string{"command", "file_path", "url", "description"} {
				if v, _ := in[k].(string); v != "" {
					n.Body = cut(tool+": "+v, 160)
					break
				}
			}
		}
		n.Provider, n.SessionID, n.Tag = provider, session, provider+":"+session+":permission"
	case "permission_resolved":
		n.Kind = Dismiss
		n.SessionID = str("sessionId")
		return n, n.SessionID != ""
	case "attention":
		n.Kind = Attention
		n.Title = agent(str("provider")) + " ha bisogno di te"
		n.Body = cut(str("reason"), 160)
		n.Provider, n.SessionID, n.Tag = str("provider"), str("sessionId"), str("provider")+":"+str("sessionId")+":attention"
	case "activity":
		k := str("provider") + ":" + str("sessionId")
		t.mu.Lock()
		defer t.mu.Unlock()
		switch str("state") {
		case "working":
			if _, ok := t.working[k]; !ok {
				t.working[k] = t.now()
			}
			return n, false
		case "idle":
			since, ok := t.working[k]
			delete(t.working, k)
			// Only a turn that took a while: a quick answer was read while it came.
			if !ok || t.now().Sub(since) < TurnThreshold {
				return n, false
			}
			n.Kind = TurnDone
			n.Title = agent(str("provider")) + " ha finito"
			n.Body = "La risposta è pronta."
			n.Provider, n.SessionID, n.Tag = str("provider"), str("sessionId"), k+":turn"
		default:
			return n, false
		}
	default:
		return n, false
	}
	return n, true
}
