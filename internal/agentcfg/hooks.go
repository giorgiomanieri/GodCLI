package agentcfg

import (
	"encoding/json"
	"os"
	"sort"
	"strings"
)

// HookEvent is one Claude hook GodCLI installs for its terminals.
type HookEvent struct {
	Name    string `json:"name"`
	Timeout int    `json:"timeout"`
	Async   bool   `json:"async"`
}

// HookStatus is what GodCLI's --settings file holds (shown only: the user's
// own settings.json is not involved).
type HookStatus struct {
	File         string      `json:"file"`
	Present      bool        `json:"present"`
	Valid        bool        `json:"valid"`
	Command      string      `json:"command"`
	Program      string      `json:"program"`
	ProgramFound bool        `json:"programFound"`
	Events       []HookEvent `json:"events"`
}

// Hooks reads GodCLI's hook settings file.
func (s *Service) Hooks() HookStatus {
	st := HookStatus{File: s.HookSettings, Events: []HookEvent{}}
	data, err := readFile(s.HookSettings)
	if err != nil || data == nil {
		return st
	}
	st.Present = true
	var doc struct {
		Hooks map[string][]struct {
			Hooks []struct {
				Type    string `json:"type"`
				Command string `json:"command"`
				Timeout int    `json:"timeout"`
				Async   bool   `json:"async"`
			} `json:"hooks"`
		} `json:"hooks"`
	}
	if json.Unmarshal(data, &doc) != nil {
		return st
	}
	st.Valid = len(doc.Hooks) > 0
	for name, groups := range doc.Hooks {
		for _, g := range groups {
			for _, h := range g.Hooks {
				st.Events = append(st.Events, HookEvent{Name: name, Timeout: h.Timeout, Async: h.Async})
				if st.Command == "" {
					st.Command = h.Command
				}
			}
		}
	}
	sort.Slice(st.Events, func(i, j int) bool { return st.Events[i].Name < st.Events[j].Name })
	if strings.HasPrefix(st.Command, "\"") {
		if end := strings.Index(st.Command[1:], "\""); end >= 0 {
			st.Program = st.Command[1 : end+1]
		}
	} else if prog, ok := strings.CutSuffix(st.Command, " hook"); ok {
		// Unquoted (a path without spaces, the short form on Windows), which PowerShell runs too.
		st.Program = prog
	}
	if st.Program != "" {
		if info, err := os.Stat(st.Program); err == nil && info.Mode().IsRegular() {
			st.ProgramFound = true
		}
	}
	return st
}
