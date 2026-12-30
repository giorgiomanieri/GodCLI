package chat

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"slices"
	"sort"
	"sync"
	"time"
)

// PermissionRequest is a question Claude Code holds until the user answers in the interface:
// a tool to allow, an AskUserQuestion, or a plan (ExitPlanMode).
type PermissionRequest struct {
	ID          string          `json:"id"`
	Provider    string          `json:"provider"`
	SessionID   string          `json:"sessionId"`
	ToolName    string          `json:"toolName"`
	Input       json.RawMessage `json:"input"`
	Suggestions json.RawMessage `json:"suggestions,omitempty"`
	CreatedAt   time.Time       `json:"createdAt"`
	// Later: the session went on without the answer, which will reach it as a message (later.go).
	Later bool `json:"later,omitempty"`
	// Delegated: the session above was asked too (parent.go).
	Delegated bool `json:"delegated,omitempty"`
	// Quiet: the session above answers in the person's place, who is not asked for now.
	Quiet bool `json:"-"`
}

// Decision is the user's answer, as Claude Code's PermissionRequest hook expects it.
type Decision struct {
	Behavior           string          `json:"behavior"`
	UpdatedInput       json.RawMessage `json:"updatedInput,omitempty"`
	UpdatedPermissions json.RawMessage `json:"updatedPermissions,omitempty"`
	Message            string          `json:"message,omitempty"`
}

type pending struct {
	req    PermissionRequest
	answer chan *Decision
}

// Permissions holds the open requests.
type Permissions struct {
	mu   sync.Mutex
	open map[string]*pending
}

// NewPermissions returns an empty registry.
func NewPermissions() *Permissions { return &Permissions{open: map[string]*pending{}} }

// Open adds a request and returns it with the channel its answer arrives on
// (nil: let the terminal ask). Call Close when the hook stops waiting.
func (p *Permissions) Open(req PermissionRequest) (PermissionRequest, <-chan *Decision) {
	b := make([]byte, 9)
	_, _ = rand.Read(b)
	req.ID = hex.EncodeToString(b)
	req.CreatedAt = time.Now().UTC()
	pe := &pending{req: req, answer: make(chan *Decision, 1)}
	p.mu.Lock()
	p.open[req.ID] = pe
	p.mu.Unlock()
	return req, pe.answer
}

// Answer delivers the user's decision; false if the request is no longer open.
func (p *Permissions) Answer(id string, d *Decision) (PermissionRequest, bool) {
	p.mu.Lock()
	pe, ok := p.open[id]
	delete(p.open, id)
	p.mu.Unlock()
	if !ok {
		return PermissionRequest{}, false
	}
	if !pe.req.Later { // else the hook has its answer already
		pe.answer <- d
	}
	return pe.req, true
}

// Close forgets a request the hook stopped waiting for. It reports false for a question the
// session no longer waits on, which stays open for the person.
func (p *Permissions) Close(id string) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if pe := p.open[id]; pe != nil && pe.req.Later {
		return false
	}
	delete(p.open, id)
	return true
}

// postpone gives the questions a session waits on the decision d, and keeps them open for the
// person. It returns how many there were.
func (p *Permissions) postpone(provider, session string, d *Decision) int {
	p.mu.Lock()
	defer p.mu.Unlock()
	n := 0
	for _, pe := range p.open {
		if pe.req.Provider == provider && pe.req.SessionID == session && pe.req.ToolName == "AskUserQuestion" && !pe.req.Later {
			pe.req.Later = true
			pe.answer <- d
			n++
		}
	}
	return n
}

// reveal shows the person a request the session above has not answered, or could not be asked
// (delegated false); ok is false when it is no longer open.
func (p *Permissions) reveal(id string, delegated bool) (req PermissionRequest, ok bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	pe := p.open[id]
	if pe == nil {
		return PermissionRequest{}, false
	}
	pe.req.Quiet, pe.req.Delegated = false, delegated
	return pe.req, true
}

// restore puts back a question whose answer could not be delivered.
func (p *Permissions) restore(req PermissionRequest) {
	p.mu.Lock()
	p.open[req.ID] = &pending{req: req, answer: make(chan *Decision, 1)}
	p.mu.Unlock()
}

// holding lists the requests of a session that it waits on: not the postponed ones.
func (p *Permissions) holding(provider, session string) []PermissionRequest {
	return slices.DeleteFunc(p.list(provider, session), func(r PermissionRequest) bool { return r.Later })
}

// Get returns an open request.
func (p *Permissions) Get(id string) (PermissionRequest, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	pe, ok := p.open[id]
	if !ok {
		return PermissionRequest{}, false
	}
	return pe.req, true
}

// ForSession lists the open requests of a session the person is asked, oldest first, the
// postponed questions last.
func (p *Permissions) ForSession(provider, session string) []PermissionRequest {
	return slices.DeleteFunc(p.list(provider, session), func(r PermissionRequest) bool { return r.Quiet })
}

func (p *Permissions) list(provider, session string) []PermissionRequest {
	p.mu.Lock()
	defer p.mu.Unlock()
	out := []PermissionRequest{}
	for _, pe := range p.open {
		if pe.req.Provider == provider && pe.req.SessionID == session {
			out = append(out, pe.req)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Later != out[j].Later {
			return out[j].Later // what holds the session comes first
		}
		return out[i].CreatedAt.Before(out[j].CreatedAt)
	})
	return out
}

var lastingDestinations = map[string]bool{"localSettings": true, "projectSettings": true, "userSettings": true}

// AlwaysAllowRules are the rules "Consenti sempre" adds, as CodeCLI does: Claude
// Code's own lasting addRules suggestions (the user's settings file replaced by
// the project's local one), else one rule for the tool (for Bash, the exact command).
func AlwaysAllowRules(req PermissionRequest) json.RawMessage {
	var suggestions []map[string]any
	_ = json.Unmarshal(req.Suggestions, &suggestions)
	var lasting []map[string]any
	for _, s := range suggestions {
		dest, _ := s["destination"].(string)
		if s["type"] == "addRules" && lastingDestinations[dest] {
			if dest == "userSettings" {
				s["destination"] = "localSettings"
			}
			lasting = append(lasting, s)
		}
	}
	if len(lasting) == 0 {
		rule := map[string]any{"toolName": req.ToolName}
		var input map[string]any
		if json.Unmarshal(req.Input, &input) == nil && req.ToolName == "Bash" {
			if cmd, ok := input["command"].(string); ok && cmd != "" {
				rule["ruleContent"] = cmd
			}
		}
		lasting = []map[string]any{{"type": "addRules", "rules": []any{rule}, "behavior": "allow", "destination": "localSettings"}}
	}
	out, _ := json.Marshal(lasting)
	return out
}
