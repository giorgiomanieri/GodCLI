package server

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"time"

	"github.com/giorgiomanieri/godcli/internal/catalog"
	"github.com/giorgiomanieri/godcli/internal/chat"
	"github.com/giorgiomanieri/godcli/internal/coda"
	"github.com/giorgiomanieri/godcli/internal/transcript"
)

// The part of the queue GodCLI fills by itself, for every agent: what a session is doing
// (the title the agent gave its turn, with the step of its plan), the messages that still wait and
// what it asks the person. The files the agents write keep only what GodCLI cannot see.

const autoTextMax = 160

// addLive merges what GodCLI sees into the rows read from the files.
func (cr *codaRoutes) addLive(ctx context.Context, project string, known map[string]catalog.Session, rows []codaRow) []codaRow {
	if cr.live == nil {
		return rows
	}
	for _, a := range cr.live() {
		if !sameFolder(a.Cwd, project) {
			continue
		}
		i := slices.IndexFunc(rows, func(r codaRow) bool { return r.SessionID == a.SessionID })
		busy := a.State == "working" || a.State == "waiting"
		var tasks []coda.Task
		if busy && cr.messages != nil {
			tasks = liveTasks(project, a, cr.messages(ctx, a.Provider, a.SessionID))
		}
		if i < 0 {
			if len(tasks) == 0 && len(a.Asks) == 0 {
				continue
			}
			row := codaRow{Entry: coda.Entry{SessionID: a.SessionID, Tasks: []coda.Task{}, Waiting: []string{}}, Provider: a.Provider}
			if s, ok := known[a.SessionID]; ok {
				row.Title, row.Archived = s.Title, s.Archived
				row.Name = strings.TrimSpace(s.CustomTitle)
			}
			rows = append(rows, row)
			i = len(rows) - 1
		}
		row := &rows[i]
		row.Provider, row.Asks = a.Provider, a.Asks
		// What the file calls "in progress" may be old: GodCLI sees what runs now.
		row.Tasks = append(tasks, slices.DeleteFunc(row.Tasks, func(t coda.Task) bool { return t.State == coda.Running })...)
		if row.Tasks == nil {
			row.Tasks = []coda.Task{}
		}
	}
	return rows
}

// line is the start of a message on one line.
func line(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > autoTextMax {
		s = string(r[:autoTextMax-1]) + "…"
	}
	return s
}

// asked reports whether m is a request the person (or another session) wrote.
func asked(m transcript.Message) bool {
	text := strings.TrimSpace(m.Content)
	return m.Role == "user" && !m.IsLocalCommand && !m.IsLocalCommandStdout && !m.IsCompactSummary && m.CommandName == "" &&
		text != "" && !strings.HasPrefix(text, "<") && !strings.HasPrefix(text, coda.MessagePrefix)
}

// todoStep is the step in progress in the last plan written among messages ("" for none):
// Claude's TodoWrite, and Codex's update_plan, which reads the same.
func todoStep(messages []transcript.Message) string {
	for i := len(messages) - 1; i >= 0; i-- {
		if messages[i].ToolName != "TodoWrite" {
			continue
		}
		raw := []byte(messages[i].ToolInput)
		var quoted string
		if json.Unmarshal(raw, &quoted) == nil {
			raw = []byte(quoted)
		}
		var in struct {
			Todos []struct {
				Content    string `json:"content"`
				ActiveForm string `json:"activeForm"`
				Status     string `json:"status"`
			} `json:"todos"`
		}
		if json.Unmarshal(raw, &in) != nil {
			return ""
		}
		for _, t := range in.Todos {
			if t.Status == "in_progress" {
				if t.ActiveForm != "" {
					return line(t.ActiveForm)
				}
				return line(t.Content)
			}
		}
		return ""
	}
	return ""
}

// oldest is when the first dated message was written (zero for none).
func oldest(messages []transcript.Message) time.Time {
	for _, m := range messages {
		if at, err := time.Parse(time.RFC3339Nano, m.Timestamp); err == nil {
			return at
		}
	}
	return time.Time{}
}

// liveTasks is what a busy session does and what waits for it. These tasks have no id:
// there is nothing to pause or resume by name.
func liveTasks(project string, a chat.SessionActivity, messages []transcript.Message) []coda.Task {
	out := []coda.Task{}
	last, seen := -1, map[string]bool{}
	for i, m := range messages {
		if m.Role == "user" {
			seen[line(m.Content)] = true
		}
		if asked(m) {
			last = i
		}
	}
	since := oldest(messages)
	title, step := line(coda.TurnTitle(project, a.SessionID)), ""
	for _, s := range coda.TurnPlan(project, a.SessionID) {
		if s.State == coda.StepRunning {
			step = s.Text
		}
	}
	if step == "" {
		step = todoStep(messages[last+1:])
	}
	switch {
	case title != "" && step != "":
		out = append(out, coda.Task{Text: title + " — " + step, State: coda.Running})
	case title != "" || step != "":
		out = append(out, coda.Task{Text: title + step, State: coda.Running})
	}
	for i, text := range a.Sent {
		if transcript.PermissionMessage(text) {
			continue
		}
		text, _ = transcript.SessionMessage(text) // its row in the transcript has no header either
		// A message sent before everything read here went in long ago: a waiting one is
		// taken at the next step of the turn, not after all these.
		if i < len(a.SentAt) && a.SentAt[i].Before(since) {
			continue
		}
		if t := line(text); t != "" && !seen[t] && !strings.HasPrefix(t, "/") && !strings.HasPrefix(t, coda.MessagePrefix) {
			out = append(out, coda.Task{Text: t, State: coda.Queued})
		}
	}
	return out
}
