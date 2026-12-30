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
	Type        string          `json:"type"`
	Role        string          `json:"role"`
	Kind        string          `json:"kind"`
	Name        string          `json:"name"`
	CallID      string          `json:"call_id"`
	ID          string          `json:"id"`
	Reason      string          `json:"reason"`
	Message     json.RawMessage `json:"message"`
	Content     json.RawMessage `json:"content"`
	Summary     json.RawMessage `json:"summary"`
	Arguments   json.RawMessage `json:"arguments"`
	Input       json.RawMessage `json:"input"`
	Output      json.RawMessage `json:"output"`
	Action      json.RawMessage `json:"action"`
	Item        json.RawMessage `json:"item"`
	Success     json.RawMessage `json:"success"`
	Stdout      json.RawMessage `json:"stdout"`
	Stderr      json.RawMessage `json:"stderr"`
	LocalImages []string        `json:"local_images"`
	Images      []string        `json:"images"`
	Error       json.RawMessage `json:"error"`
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

// xItem is the item of an item_completed event; only the fields read here are declared.
type xItem struct {
	Type    string          `json:"type"`
	Kind    string          `json:"kind"`
	ID      string          `json:"id"`
	Content json.RawMessage `json:"content"`
	Query   string          `json:"query"`
	Action  json.RawMessage `json:"action"`
	Results json.RawMessage `json:"results"`
}

// searchQuery reads the query of a search action: {query} or {queries: [...]}.
func searchQuery(action json.RawMessage) string {
	var a struct {
		Query   *string  `json:"query"`
		Queries []string `json:"queries"`
	}
	if len(action) == 0 || json.Unmarshal(action, &a) != nil {
		return ""
	}
	if a.Query != nil && *a.Query != "" {
		return *a.Query
	}
	return strings.Join(a.Queries, " | ")
}

// searchResultsText lists the title and address of each web search result, one per line.
func searchResultsText(raw json.RawMessage) string {
	var rs []struct {
		Title string `json:"title"`
		URL   string `json:"url"`
	}
	if len(raw) == 0 || json.Unmarshal(raw, &rs) != nil {
		return ""
	}
	var sb strings.Builder
	for _, r := range rs {
		if r.URL == "" && r.Title == "" {
			continue
		}
		sb.WriteString(strings.TrimSpace(r.Title + " " + r.URL))
		sb.WriteByte('\n')
	}
	return strings.TrimRight(sb.String(), "\n")
}

func codexImage(v string) (Image, bool) {
	if strings.TrimSpace(v) == "" {
		return Image{}, false
	}
	if strings.HasPrefix(v, "data:") {
		return imageFromDataURL(v)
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

// CodexFailure reads the error of a task_complete event: what it says ("" for no error), and whether
// the API refused the conversation itself, which it will do again.
func CodexFailure(raw json.RawMessage) (message string, refused bool) {
	var e struct {
		Message string          `json:"message"`
		Info    json.RawMessage `json:"codex_error_info"`
	}
	if len(raw) == 0 || isNull(raw) || json.Unmarshal(raw, &e) != nil {
		return "", false
	}
	message, refused = strings.TrimSpace(e.Message), string(e.Info) == `"bad_request"`
	// Codex passes some answers of the API on as they came.
	var api struct {
		Error struct {
			Message string `json:"message"`
			Type    string `json:"type"`
		} `json:"error"`
	}
	if strings.HasPrefix(message, "{") && json.Unmarshal([]byte(message), &api) == nil && api.Error.Message != "" {
		message, refused = strings.TrimSpace(api.Error.Message), refused || api.Error.Type == "invalid_request_error"
	}
	if message == "" {
		message = "error"
	}
	return message, refused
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
		text, files, pathImages := parseAttachments(text)
		for _, im := range pathImages {
			dup := false
			for _, have := range images {
				dup = dup || (have.Path != "" && strings.EqualFold(have.Path, im.Path))
			}
			if !dup {
				images = append(images, im)
			}
		}
		if strings.TrimSpace(text) == "" && len(images) == 0 && len(files) == 0 {
			return
		}
		sessionNote(add(Message{Kind: KindText, Role: "user", Content: text, Images: images, Files: files}))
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
			var item xItem
			if len(p.Item) == 0 || p.Item[0] != '{' {
				break
			}
			_ = json.Unmarshal(p.Item, &item) // a field of an unexpected type leaves the others filled
			if item.Type == "Extension" && item.Kind == "web.search" {
				q := searchQuery(item.Action)
				if q == "" {
					q = item.Query
				}
				if strings.TrimSpace(q) == "" {
					break
				}
				id := item.ID
				if id == "" {
					id = "codex-search-" + strconv.FormatInt(offset, 10)
				}
				add(Message{Kind: KindToolUse, ToolName: "WebSearch", ToolInput: jsonString(mustJSON(map[string]string{"query": q})), ToolID: id,
					ToolResult: &ToolResult{Content: truncateChars(searchResultsText(item.Results)), Timestamp: l.Timestamp}})
				break
			}
			if item.Type == "UserMessage" {
				text := codexText(item.Content, false)
				var images []Image
				var parts []struct {
					Type     string `json:"type"`
					Path     string `json:"path"`
					ImageURL string `json:"image_url"`
				}
				if json.Unmarshal(item.Content, &parts) == nil {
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
		case "task_complete":
			// A turn that failed says so only here.
			if why, _ := CodexFailure(p.Error); why != "" {
				add(Message{Kind: KindTaskNotification, Summary: why, Status: "error"})
			}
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
			if q := searchQuery(p.Action); q != "" {
				id := p.ID
				if id == "" {
					id = "codex-search-" + strconv.FormatInt(offset, 10)
				}
				add(Message{Kind: KindToolUse, ToolName: "WebSearch", ToolInput: jsonString(mustJSON(map[string]string{"query": q})), ToolID: id})
			}
		case "local_shell_call":
			id := p.CallID
			if id == "" {
				id = p.ID
			}
			if id == "" {
				id = "codex-call-" + strconv.FormatInt(offset, 10)
			}
			add(Message{Kind: KindToolUse, ToolName: "Bash", ToolInput: jsonString(mustJSON(map[string]string{"command": localShellCommand(p.Action)})), ToolID: id})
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
			case "apply_patch":
				for _, m := range patchMessages(patchTextOf(raw), id) {
					add(m)
				}
			case "exec":
				for _, m := range execMessages(raw, id) {
					add(m)
				}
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

// codexResult is what a result line says about one call: a call's output, or the outcome
// patch_apply_end reports for a patch.
type codexResult struct {
	callID    string
	output    string
	timestamp string
	patch     bool // patch_apply_end
	failed    bool // patch_apply_end with success:false
}

// codexResultIn reads a function_call_output, custom_tool_call_output or patch_apply_end line.
func codexResultIn(line []byte) (r codexResult, ok bool) {
	var l xLine
	if json.Unmarshal(line, &l) != nil || len(l.Payload) == 0 {
		return r, false
	}
	var p xPayload
	if json.Unmarshal(l.Payload, &p) != nil {
		return r, false
	}
	r.callID, r.timestamp = p.CallID, l.Timestamp
	switch p.Type {
	case "function_call_output", "custom_tool_call_output":
		r.output = codexOutputText(p.Output)
	case "patch_apply_end":
		r.patch = true
		r.failed = string(bytes.TrimSpace(p.Success)) == "false"
		if r.failed {
			r.output, _ = contentIsString(p.Stderr)
			if r.output == "" {
				r.output, _ = contentIsString(p.Stdout)
			}
			if r.output == "" {
				r.output = "Patch failed"
			}
		}
	default:
		return r, false
	}
	return r, r.callID != ""
}

// tokenUsageIn reads a token_count line: the tokens now in the context and the context window.
// The context is the last request's total, which Codex lowers after a compaction;
// total_token_usage adds up every request of the session and only grows.
func tokenUsageIn(line []byte) *TokenUsage {
	var l struct {
		Payload struct {
			Info *struct {
				Last struct {
					TotalTokens int64 `json:"total_tokens"`
				} `json:"last_token_usage"`
				Window int64 `json:"model_context_window"`
			} `json:"info"`
		} `json:"payload"`
	}
	if json.Unmarshal(line, &l) != nil || l.Payload.Info == nil {
		return nil
	}
	u := &TokenUsage{Used: l.Payload.Info.Last.TotalTokens, Total: l.Payload.Info.Window}
	if u.Total == 0 {
		u.Total = 200000
	}
	return u
}
