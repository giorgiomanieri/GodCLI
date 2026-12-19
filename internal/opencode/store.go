package opencode

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/giorgiomanieri/godcli/internal/transcript"
	_ "modernc.org/sqlite" // the "sqlite" driver
)

func openReadOnly(path string) (*sql.DB, error) {
	db, err := sql.Open("sqlite", "file:"+filepath.ToSlash(path)+"?mode=ro&_pragma=busy_timeout(3000)")
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	return db, nil
}

// Session is one OpenCode session as its database lists it.
type Session struct {
	ID, Cwd, Title, Model string
	Created, Updated      time.Time
}

var forkTitle = regexp.MustCompile(`\(fork #\d+\)\s*$`)

func columns(ctx context.Context, db *sql.DB, table string) map[string]bool {
	out := map[string]bool{}
	rows, err := db.QueryContext(ctx, "SELECT name FROM pragma_table_info(?)", table)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var n string
		if rows.Scan(&n) == nil {
			out[n] = true
		}
	}
	return out
}

// ListSessions lists the main sessions (not subagents, not archived, not forks)
// updated after since (zero: all).
func ListSessions(ctx context.Context, db *sql.DB, since time.Time) ([]Session, error) {
	cols := columns(ctx, db, "session")
	if !cols["id"] {
		return nil, fmt.Errorf("not an OpenCode database")
	}
	opt := func(c, def string) string {
		if cols[c] {
			return "s." + c
		}
		return def
	}
	q := "SELECT s.id, COALESCE(" + opt("directory", "''") + ", ''), COALESCE(" + opt("title", "''") + ", ''), COALESCE(" + opt("time_created", "0") + ", 0), " +
		"COALESCE(" + opt("time_updated", "0") + ", 0), COALESCE(p.worktree, ''), COALESCE(" + opt("model", "''") + ", ''), COALESCE(" + opt("agent", "''") + ", '') " +
		"FROM session s LEFT JOIN project p ON p.id = s.project_id WHERE 1=1"
	if cols["time_archived"] {
		q += " AND s.time_archived IS NULL"
	}
	if cols["parent_id"] {
		q += " AND s.parent_id IS NULL"
	}
	var args []any
	if !since.IsZero() && cols["time_updated"] {
		q += " AND COALESCE(s.time_updated, s.time_created, 0) >= ?"
		args = append(args, since.UnixMilli())
	}
	rows, err := db.QueryContext(ctx, q, args...)
	if err != nil {
		// Older databases have no project table.
		q2 := strings.Replace(strings.Replace(q, "LEFT JOIN project p ON p.id = s.project_id", "", 1), "COALESCE(p.worktree, '')", "''", 1)
		if rows, err = db.QueryContext(ctx, q2, args...); err != nil {
			return nil, err
		}
	}
	defer rows.Close()
	var out []Session
	for rows.Next() {
		var s Session
		var created, updated int64
		var worktree, model, agent string
		if err := rows.Scan(&s.ID, &s.Cwd, &s.Title, &created, &updated, &worktree, &model, &agent); err != nil {
			continue
		}
		if strings.HasPrefix(agent, "sidequestion") || forkTitle.MatchString(s.Title) || !validID(s.ID) {
			continue
		}
		if s.Cwd == "" {
			s.Cwd = worktree
		}
		s.Created, s.Updated = msTime(created), msTime(updated)
		if s.Updated.IsZero() {
			s.Updated = s.Created
		}
		s.Model = modelName(model)
		out = append(out, s)
	}
	return out, rows.Err()
}

// msTime reads OpenCode's times: milliseconds, or seconds in old rows.
func msTime(v int64) time.Time {
	switch {
	case v <= 0:
		return time.Time{}
	case v < 1e12:
		return time.Unix(v, 0)
	}
	return time.UnixMilli(v)
}

// modelName is "provider/model" from the model column (JSON or plain text).
func modelName(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" || raw[0] != '{' {
		return raw
	}
	var m struct {
		ID, Model, Name, Value string
		ProviderID             string `json:"providerID"`
		ProviderId             string `json:"providerId"`
		ModelID                string `json:"modelID"`
	}
	if json.Unmarshal([]byte(raw), &m) != nil {
		return ""
	}
	id := firstOf(m.ID, m.ModelID, m.Model, m.Name, m.Value)
	prov := firstOf(m.ProviderID, m.ProviderId)
	if prov != "" && id != "" && !strings.HasPrefix(id, prov+"/") {
		return prov + "/" + id
	}
	return id
}

type msgData struct {
	Role       string `json:"role"`
	ModelID    string `json:"modelID"`
	ProviderID string `json:"providerID"`
	Error      *struct {
		Name string `json:"name"`
		Data struct {
			Message string `json:"message"`
		} `json:"data"`
	} `json:"error"`
}

type partData struct {
	Type   string `json:"type"`
	Text   string `json:"text"`
	Tool   string `json:"tool"`
	CallID string `json:"callID"`
	State  struct {
		Status string          `json:"status"`
		Input  json.RawMessage `json:"input"`
		Output json.RawMessage `json:"output"`
		Error  json.RawMessage `json:"error"`
	} `json:"state"`
	Filename string `json:"filename"`
	URL      string `json:"url"`
	Mime     string `json:"mime"`
}

// ReadMessages reads one session's conversation, oldest first, and the model of its last answer.
func ReadMessages(ctx context.Context, db *sql.DB, sessionID string) ([]transcript.Message, string, error) {
	type msg struct {
		id   string
		data msgData
		at   time.Time
	}
	rows, err := db.QueryContext(ctx, "SELECT id, data, COALESCE(time_created, 0) FROM message WHERE session_id = ? ORDER BY COALESCE(time_created, 0), id", sessionID)
	if err != nil {
		return nil, "", err
	}
	var msgs []msg
	byID := map[string]int{}
	for rows.Next() {
		var m msg
		var data string
		var at int64
		if rows.Scan(&m.id, &data, &at) != nil {
			continue
		}
		_ = json.Unmarshal([]byte(data), &m.data)
		m.at = msTime(at)
		byID[m.id] = len(msgs)
		msgs = append(msgs, m)
	}
	rows.Close()
	parts := make([][]partData, len(msgs))
	partIDs := make([][]string, len(msgs))
	prow, err := db.QueryContext(ctx, "SELECT id, message_id, data FROM part WHERE session_id = ? ORDER BY COALESCE(time_created, 0), id", sessionID)
	if err != nil {
		return nil, "", err
	}
	for prow.Next() {
		var id, mid, data string
		if prow.Scan(&id, &mid, &data) != nil {
			continue
		}
		i, ok := byID[mid]
		if !ok {
			continue
		}
		var p partData
		if json.Unmarshal([]byte(data), &p) == nil {
			parts[i] = append(parts[i], p)
			partIDs[i] = append(partIDs[i], id)
		}
	}
	prow.Close()
	var out []transcript.Message
	model := ""
	for i, m := range msgs {
		ts := m.at.UTC().Format(time.RFC3339Nano)
		role := m.data.Role
		if role == "assistant" && m.data.ModelID != "" {
			model = m.data.ModelID
			if m.data.ProviderID != "" {
				model = m.data.ProviderID + "/" + m.data.ModelID
			}
		}
		for j, p := range parts[i] {
			base := transcript.Message{ID: m.id + "_" + partIDs[i][j], Timestamp: ts, Role: role}
			switch p.Type {
			case "text":
				text := p.Text
				if role == "user" {
					text = stripAttachments(text)
				}
				text = unwrapLiteral(text)
				if strings.TrimSpace(text) == "" {
					continue
				}
				base.Kind, base.Content = transcript.KindText, text
			case "reasoning":
				if strings.TrimSpace(p.Text) == "" {
					continue
				}
				base.Kind, base.Content, base.Role = transcript.KindThinking, p.Text, "assistant"
			case "tool":
				base.Kind, base.Role = transcript.KindToolUse, "assistant"
				base.ToolName, base.ToolID = p.Tool, p.CallID
				base.ToolInput = p.State.Input
				if len(base.ToolInput) == 0 || !json.Valid(base.ToolInput) {
					base.ToolInput = json.RawMessage("{}")
				}
				switch p.State.Status {
				case "completed":
					base.ToolResult = &transcript.ToolResult{Content: rawText(p.State.Output)}
				case "error":
					base.ToolResult = &transcript.ToolResult{Content: rawText(p.State.Error), IsError: true}
				}
			case "file":
				if role != "user" || p.URL == "" || !strings.HasPrefix(p.URL, "file://") {
					continue
				}
				base.Kind = transcript.KindText
				path := strings.TrimPrefix(p.URL, "file://")
				if strings.HasPrefix(p.Mime, "image/") {
					base.Images = []transcript.Image{{Path: path}}
				} else {
					base.Files = []transcript.File{{Path: path, Name: p.Filename}}
				}
			default:
				continue
			}
			out = append(out, base)
		}
		if e := m.data.Error; e != nil && e.Name != "MessageAbortedError" {
			text := firstOf(e.Data.Message, e.Name)
			out = append(out, transcript.Message{ID: m.id + "_error", Timestamp: ts, Kind: transcript.KindTaskNotification, Summary: text, Status: "error"})
		}
	}
	return out, model, nil
}

// unwrapLiteral reads a text OpenCode stored as a JSON string literal.
func unwrapLiteral(s string) string {
	t := strings.TrimSpace(s)
	if len(t) >= 2 && t[0] == '"' && t[len(t)-1] == '"' {
		var v string
		if json.Unmarshal([]byte(t), &v) == nil {
			return v
		}
	}
	return s
}

var attachTags = regexp.MustCompile(`(?s)\s*<(images|files)_input>.*?</(images|files)_input>\s*`)

func stripAttachments(s string) string {
	return strings.TrimSpace(attachTags.ReplaceAllString(s, "\n"))
}

func rawText(raw json.RawMessage) string {
	if len(raw) == 0 || string(raw) == "null" {
		return ""
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	return string(raw)
}

func firstOf(v ...string) string {
	for _, s := range v {
		if s != "" {
			return s
		}
	}
	return ""
}

// validID accepts OpenCode's ids ("ses_..."): letters, digits, - and _.
func validID(id string) bool {
	if id == "" || len(id) > 100 {
		return false
	}
	for _, r := range id {
		if !(r == '-' || r == '_' || r >= '0' && r <= '9' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z') {
			return false
		}
	}
	return true
}
