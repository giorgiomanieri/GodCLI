package transcript

import (
	"bytes"
	"encoding/json"
	"regexp"
	"strconv"
	"strings"
)

// MemoryCitation is a memory file a Codex reply drew on.
type MemoryCitation struct {
	Source string `json:"source"`
	Note   string `json:"note,omitempty"`
}

type xLine struct {
	Timestamp string          `json:"timestamp"`
	Type      string          `json:"type"`
	Payload   json.RawMessage `json:"payload"`
}

type xPayload struct {
	Type      string          `json:"type"`
	Role      string          `json:"role"`
	Kind      string          `json:"kind"`
	Name      string          `json:"name"`
	CallID    string          `json:"call_id"`
	ID        string          `json:"id"`
	Reason    string          `json:"reason"`
	Message   json.RawMessage `json:"message"`
	Content   json.RawMessage `json:"content"`
	Summary   json.RawMessage `json:"summary"`
	Arguments json.RawMessage `json:"arguments"`
	Input     json.RawMessage `json:"input"`
	Output    json.RawMessage `json:"output"`
	Action    *struct {
		Query string `json:"query"`
	} `json:"action"`
	Item *struct {
		Type    string          `json:"type"`
		Content json.RawMessage `json:"content"`
	} `json:"item"`
	LocalImages []string `json:"local_images"`
	Images      []string `json:"images"`
}

var (
	memBlockRE   = regexp.MustCompile(`(?is)<oai-mem-citation>(.*?)</oai-mem-citation>\s*$`)
	memEntriesRE = regexp.MustCompile(`(?is)<citation_entries>(.*?)</citation_entries>`)
	planOpenRE   = regexp.MustCompile(`(?i)^\s*<proposed_plan>[ \t]*(?:\r?\n)?`)
	planCloseRE  = regexp.MustCompile(`(?i)(?:\r?\n)?[ \t]*</proposed_plan>\s*$`)
)

func readProposedPlan(text string) string {
	loc := planOpenRE.FindStringIndex(text)
	if loc == nil {
		return ""
	}
	body := planCloseRE.ReplaceAllString(text[loc[1]:], "")
	return strings.TrimSpace(body)
}

func readMemoryCitations(text string) (string, []MemoryCitation) {
	loc := memBlockRE.FindStringSubmatchIndex(text)
	if loc == nil {
		return text, nil
	}
	var cites []MemoryCitation
	if e := memEntriesRE.FindStringSubmatch(text[loc[2]:loc[3]]); e != nil {
		for _, line := range strings.Split(e[1], "\n") {
			entry := strings.TrimSpace(line)
			if entry == "" {
				continue
			}
			source, note := entry, ""
			if i := strings.Index(entry, "|note="); i >= 0 {
				source = strings.TrimSpace(entry[:i])
				note = strings.TrimSpace(entry[i+len("|note="):])
				note = strings.TrimSpace(strings.TrimSuffix(strings.TrimPrefix(note, "["), "]"))
			}
			if source != "" {
				cites = append(cites, MemoryCitation{Source: source, Note: note})
			}
		}
	}
	prose := strings.TrimRight(text[:loc[0]], " \t\r\n")
	return prose, cites
}

// codexText joins the text parts of a content list (or a plain string) with newlines.
func codexText(content json.RawMessage, anyType bool) string {
	content = bytes.TrimSpace(content)
	if s, ok := contentIsString(content); ok {
		return s
	}
	if len(content) == 0 || content[0] != '[' {
		return ""
	}
	var parts []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	if json.Unmarshal(content, &parts) != nil {
		return ""
	}
	var texts []string
	for _, p := range parts {
		if p.Text == "" {
			continue
		}
		if anyType || p.Type == "input_text" || p.Type == "output_text" || p.Type == "text" {
			texts = append(texts, p.Text)
		}
	}
	return strings.Join(texts, "\n")
}

func codexImage(v string) (Image, bool) {
	if strings.TrimSpace(v) == "" {
		return Image{}, false
	}
	if strings.HasPrefix(v, "data:") {
		return Image{Data: v}, true
	}
	return Image{Path: strings.ReplaceAll(v, "\\", "/")}, true
}

func rawText(r json.RawMessage) (string, bool) {
	r = bytes.TrimSpace(r)
	if len(r) == 0 || string(r) == "null" {
		return "", false
	}
	if s, ok := contentIsString(r); ok {
		return s, true
	}
	return string(r), true
}

// toolInputOf is a call's input the way CodeCLI passes it on: as written.
func toolInputOf(r json.RawMessage) json.RawMessage {
	r = bytes.TrimSpace(r)
	if len(r) == 0 {
		return nil
	}
	return r
}

// normalizeCodexLine turns one rollout line into chat messages.
func normalizeCodexLine(line []byte, sessionID string, offset int64) ([]Message, error) {
	var l xLine
	if err := json.Unmarshal(line, &l); err != nil {
		return nil, err
	}
	var p xPayload
	if len(l.Payload) == 0 || l.Payload[0] != '{' {
		return nil, nil
	}
	if err := json.Unmarshal(l.Payload, &p); err != nil {
		return nil, err
	}
	var out []Message
	add := func(m Message) *Message {
		m.ID = "codex-" + strconv.FormatInt(offset, 10)
		if len(out) > 0 {
			m.ID += "_" + strconv.Itoa(len(out))
		}
		m.SessionID, m.Provider, m.Timestamp = sessionID, ProviderCodex, l.Timestamp
		out = append(out, m)
		return &out[len(out)-1]
	}
	user := func(text string, images []Image) {
		text, files := parseFilesInput(text)
		if strings.TrimSpace(text) == "" && len(images) == 0 && len(files) == 0 {
			return
		}
		add(Message{Kind: KindText, Role: "user", Content: text, Images: images, Files: files})
	}

	switch l.Type {
	case "event_msg":
		switch p.Type {
		case "user_message":
			msg, _ := contentIsString(p.Message)
			if (p.Kind == "" || p.Kind == "plain") && strings.TrimSpace(msg) != "" {
				var images []Image
				for _, v := range append(append([]string{}, p.LocalImages...), p.Images...) {
					if im, ok := codexImage(v); ok {
						images = append(images, im)
					}
				}
				user(msg, images)
			}
		case "item_completed":
			if p.Item != nil && p.Item.Type == "UserMessage" {
				text := codexText(p.Item.Content, false)
				var images []Image
				var parts []struct {
					Type     string `json:"type"`
					Path     string `json:"path"`
					ImageURL string `json:"image_url"`
				}
				if json.Unmarshal(p.Item.Content, &parts) == nil {
					for _, e := range parts {
						v := ""
						switch e.Type {
						case "local_image":
							v = e.Path
						case "image":
							v = e.ImageURL
						}
						if im, ok := codexImage(v); ok {
							images = append(images, im)
						}
					}
				}
				if strings.TrimSpace(text) != "" || len(images) > 0 {
					user(text, images)
				}
			}
		case "turn_aborted":
			s := "Turn aborted (" + p.Reason + ")"
			if p.Reason == "interrupted" {
				s = "Turn interrupted"
			} else if p.Reason == "" {
				s = "Turn aborted (unknown)"
			}
			add(Message{Kind: KindTaskNotification, Summary: s, Status: "info"})
		case "context_compacted":
			add(Message{Kind: KindTaskNotification, Summary: "Context compacted", Status: "info"})
		}
	case "response_item":
		switch p.Type {
		case "message":
			if p.Role != "assistant" {
				break
			}
			text, cites := readMemoryCitations(codexText(p.Content, false))
			if strings.TrimSpace(text) == "" {
				break
			}
			if plan := readProposedPlan(text); plan != "" {
				id := p.ID
				if id == "" {
					id = "codex-plan-" + strconv.FormatInt(offset, 10)
				}
				m := add(Message{Kind: KindToolUse, ToolName: "ExitPlanMode", ToolInput: jsonString(mustJSON(map[string]string{"plan": plan})), ToolID: id})
				m.MemoryCitations = cites
				break
			}
			m := add(Message{Kind: KindText, Role: "assistant", Content: text})
			m.MemoryCitations = cites
		case "reasoning":
			var items []struct {
				Text string `json:"text"`
			}
			_ = json.Unmarshal(p.Summary, &items)
			var texts []string
			for _, it := range items {
				if it.Text != "" {
					texts = append(texts, it.Text)
				}
			}
			if text := strings.Join(texts, "\n"); strings.TrimSpace(text) != "" {
				add(Message{Kind: KindThinking, Content: text})
			}
		case "web_search_call":
			if p.Action != nil && p.Action.Query != "" {
				id := p.ID
				if id == "" {
					id = "codex-search-" + strconv.FormatInt(offset, 10)
				}
				add(Message{Kind: KindToolUse, ToolName: "WebSearch", ToolInput: jsonString(mustJSON(map[string]string{"query": p.Action.Query})), ToolID: id})
			}
		case "function_call", "custom_tool_call":
			if codexIgnoredTool(p.Name) {
				break
			}
			id := p.CallID
			if id == "" {
				id = "codex-call-" + strconv.FormatInt(offset, 10)
			}
			name := p.Name
			if name == "" {
				name = "tool"
			}
			raw := p.Arguments
			if p.Type == "custom_tool_call" {
				raw = p.Input
			}
			switch name {
			case "spawn_agent":
				add(Message{Kind: KindToolUse, ToolName: "Task", ToolInput: jsonString(mustJSON(map[string]string{"description": humanize(spawnTaskName(raw))})), ToolID: id})
			case "update_plan":
				add(Message{Kind: KindToolUse, ToolName: "TodoWrite", ToolInput: jsonString(planTodos(raw)), ToolID: id})
			case "shell_command", "exec_command":
				add(Message{Kind: KindToolUse, ToolName: "Bash", ToolInput: jsonString(mustJSON(map[string]string{"command": shellCommandOf(raw)})), ToolID: id})
			default:
				add(Message{Kind: KindToolUse, ToolName: name, ToolInput: toolInputOf(raw), ToolID: id})
			}
		}
	}
	return out, nil
}

func mustJSON(v any) string { b, _ := json.Marshal(v); return string(b) }

func humanize(name string) string {
	name = strings.NewReplacer("__", " ", "_", " ").Replace(name)
	words := strings.Split(name, " ")
	for i, w := range words {
		if w != "" {
			words[i] = strings.ToUpper(w[:1]) + w[1:]
		}
	}
	return strings.Join(words, " ")
}

func spawnTaskName(raw json.RawMessage) string {
	s, _ := rawText(raw)
	var a struct {
		TaskName string `json:"task_name"`
	}
	_ = json.Unmarshal([]byte(s), &a)
	if a.TaskName == "" {
		return "agent"
	}
	return a.TaskName
}

func shellCommandOf(raw json.RawMessage) string {
	s, _ := rawText(raw)
	var a struct {
		Command any `json:"command"`
		Cmd     any `json:"cmd"`
	}
	if json.Unmarshal([]byte(s), &a) != nil {
		return s
	}
	v := a.Command
	if v == nil {
		v = a.Cmd
	}
	switch t := v.(type) {
	case nil:
		return ""
	case string:
		return t
	case []any:
		var parts []string
		for _, e := range t {
			parts = append(parts, toStr(e))
		}
		return strings.Join(parts, ",")
	}
	return toStr(v)
}

func toStr(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	b, _ := json.Marshal(v)
	return string(b)
}

func planTodos(raw json.RawMessage) string {
	s, _ := rawText(raw)
	var a struct {
		Plan []struct {
			Step    string `json:"step"`
			Content string `json:"content"`
			Status  string `json:"status"`
		} `json:"plan"`
	}
	type todo struct {
		Content string `json:"content"`
		Status  string `json:"status"`
	}
	todos := []todo{}
	if json.Unmarshal([]byte(s), &a) == nil {
		for _, st := range a.Plan {
			c := st.Step
			if c == "" {
				c = st.Content
			}
			status := st.Status
			if status == "" {
				status = "pending"
			}
			todos = append(todos, todo{c, status})
		}
	}
	return mustJSON(map[string]any{"todos": todos})
}

var (
	reRunning   = regexp.MustCompile(`(?i)^Script running with cell ID\s+\S+[^\n]*\n?`)
	reScript    = regexp.MustCompile(`(?i)^Script (?:completed|failed)[^\n]*\n?`)
	reWall      = regexp.MustCompile(`(?i)^Wall time[^\n]*\n?`)
	reOutput    = regexp.MustCompile(`(?i)^Output:\s*\n?`)
	reScriptErr = regexp.MustCompile(`(?i)^Script error:\s*\n?`)
	reTrunc     = regexp.MustCompile(`(?i)^Warning: truncated output[^\n]*\n(?:Total output lines:[^\n]*\n)?\n?`)
	reExit      = regexp.MustCompile(`(?i)^Exit code:\s*(-?\d+)[^\n]*\n?`)
	reWall2     = regexp.MustCompile(`(?i)^Wall time:[^\n]*\n?`)
	reLines     = regexp.MustCompile(`(?i)^Total output lines:[^\n]*\n?`)
)

// cleanShellOutput strips the two envelopes Codex wraps shell output in and lifts the exit code.
func cleanShellOutput(out string) (string, *int) {
	if loc := reRunning.FindStringIndex(out); loc != nil {
		out = out[loc[1]:]
	} else {
		out = reScript.ReplaceAllString(out, "")
	}
	out = reWall.ReplaceAllString(out, "")
	out = reOutput.ReplaceAllString(out, "")
	out = reScriptErr.ReplaceAllString(out, "")
	if loc := reTrunc.FindStringIndex(out); loc != nil {
		out = reScriptErr.ReplaceAllString(out[loc[1]:], "")
	}
	var code *int
	if m := reExit.FindStringSubmatch(out); m != nil {
		n, _ := strconv.Atoi(m[1])
		code = &n
		out = out[len(m[0]):]
		out = reWall2.ReplaceAllString(out, "")
		out = reLines.ReplaceAllString(out, "")
		out = reOutput.ReplaceAllString(out, "")
	}
	return out, code
}

// codexOutputText is a call output as text: a string, or the text of each part joined.
func codexOutputText(raw json.RawMessage) string {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || string(raw) == "null" {
		return ""
	}
	if s, ok := contentIsString(raw); ok {
		return s
	}
	if raw[0] != '[' {
		return string(raw)
	}
	var parts []struct {
		Text string `json:"text"`
	}
	if json.Unmarshal(raw, &parts) != nil {
		return string(raw)
	}
	var sb strings.Builder
	for _, p := range parts {
		sb.WriteString(p.Text)
	}
	return sb.String()
}

// codexResultIn reads the call id and output of a function_call_output line.
func codexResultIn(line []byte) (callID string, output string, timestamp string, ok bool) {
	var l xLine
	if json.Unmarshal(line, &l) != nil || len(l.Payload) == 0 {
		return
	}
	var p xPayload
	if json.Unmarshal(l.Payload, &p) != nil {
		return
	}
	if p.Type != "function_call_output" && p.Type != "custom_tool_call_output" {
		return
	}
	return p.CallID, codexOutputText(p.Output), l.Timestamp, p.CallID != ""
}
