package chat

// SessionOfTerminal is the session a GodCLI terminal runs (ok false when none).
func (s *Service) SessionOfTerminal(terminalID string) (provider, sessionID string, ok bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	k, found := s.byTerminal[terminalID]
	if !found || publicID(k.session) == "" {
		return "", "", false
	}
	return k.provider, k.session, true
}

// State is what a session running in GodCLI is doing: "working", "waiting" (on a
// permission), "idle", "starting"; "" when it does not run in GodCLI.
func (s *Service) State(provider, sessionID string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if l := s.running[key{provider, sessionID}]; l != nil {
		if !l.ready {
			return "starting"
		}
		if l.state == "" {
			return "idle"
		}
		return l.state
	}
	if p := s.turns[key{provider, sessionID}]; p != nil {
		return p.state
	}
	return ""
}
