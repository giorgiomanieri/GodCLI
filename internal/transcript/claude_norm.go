package transcript

import (
	"bytes"
	"encoding/json"
	"strconv"
	"strings"
)

// Typed views of a Claude transcript row. Everything big is a json.RawMessage or a string the
// message needs anyway; fields the UI never reads are not declared, so the decoder skips them.
type cRow struct {
	Type             string        `json:"type"`
	UUID             string        `json:"uuid"`
	Timestamp        string        `json:"timestamp"`
	IsMeta           bool          `json:"isMeta"`
	IsCompactSummary bool          `json:"isCompactSummary"`
	ThinkingDisplay  string        `json:"thinkingDisplay"`
	Subtype          string        `json:"subtype"`
	Status           string        `json:"status"`
	CompactResult    string        `json:"compact_result"`
	CompactError     string        `json:"compact_error"`
	CompactMetaSnake *cCompactMeta `json:"compact_metadata"`
	CompactMetaCamel *cCompactMeta `json:"compactMetadata"`
	Message          *cMessage     `json:"message"`
	Attachment       *cAttachment  `json:"attachment"`
}

type cCompactMeta struct {
	Trigger     string  `json:"trigger"`
	PreTokens   float64 `json:"pre_tokens"`
	PostTokens  float64 `json:"post_tokens"`
	DurationMs  float64 `json:"duration_ms"`
	PreTokensC  float64 `json:"preTokens"`
	PostTokensC float64 `json:"postTokens"`
	DurationMsC float64 `json:"durationMs"`
}

type cAttachment struct {
	Type        string          `json:"type"`
	CommandMode string          `json:"commandMode"`
	Prompt      string          `json:"prompt"`
	SourceUUID  string          `json:"source_uuid"`
	Filename    string          `json:"filename"`
	Content     json.RawMessage `json:"content"` // a string for some attachment types, an object for "file"
}

// attachedImage reads an image a "file" attachment carries (an @-mentioned picture).
func (a *cAttachment) attachedImage() (Image, string, bool) {
	c := bytes.TrimSpace(a.Content)
	if a.Type != "file" || len(c) == 0 || c[0] != '{' {
		return Image{}, "", false
	}
	var v struct {
		Type string `json:"type"`
		File struct {
			FilePath string `json:"filePath"`
			Base64   string `json:"base64"`
			Type     string `json:"type"`
		} `json:"file"`
	}
	if json.Unmarshal(c, &v) != nil || v.Type != "image" || v.File.Base64 == "" {
		return Image{}, "", false
	}
	path := v.File.FilePath
	if path == "" {
		path = a.Filename
	}
	return inlineImage(v.File.Type, v.File.Base64), path, true
}

type cMessage struct {
	Role    string          `json:"role"`
	Model   string          `json:"model"`
	ID      string          `json:"id"`
	Content json.RawMessage `json:"content"`
	Usage   *struct {
		In  float64 `json:"input_tokens"`
		Out float64 `json:"output_tokens"`
		CR  float64 `json:"cache_read_input_tokens"`
		CC  float64 `json:"cache_creation_input_tokens"`
	} `json:"usage"`
}

type cPart struct {
	Type      string          `json:"type"`
	Text      string          `json:"text"`
	Thinking  string          `json:"thinking"`
	ID        string          `json:"id"`
	Name      string          `json:"name"`
	Input     json.RawMessage `json:"input"`
	ToolUseID string          `json:"tool_use_id"`
	Content   json.RawMessage `json:"content"`
	IsError   bool            `json:"is_error"`
	Source    *struct {
		Type      string  `json:"type"`
		MediaType string  `json:"media_type"`
		Data      *string `json:"data"`
	} `json:"source"`
}

// countVisible counts what a page shows: tool results that name their call are drawn on the call.
func countVisible(msgs []Message) int {
	n := 0
	for i := range msgs {
		if !(msgs[i].Kind == KindToolResult && msgs[i].ToolID != "") {
			n++
		}
	}
	return n
}

func contentIsString(c json.RawMessage) (string, bool) {
	c = bytes.TrimSpace(c)
	if len(c) > 0 && c[0] == '"' {
		var s string
		if json.Unmarshal(c, &s) == nil {
			return s, true
		}
	}
	return "", false
}

func validModel(m string) string {
	m = strings.TrimSpace(m)
	if m == "" || (strings.HasPrefix(m, "<") && strings.HasSuffix(m, ">")) {
		return ""
	}
	return m
}

func f2i(f float64) int64 { return int64(f) }

// normalizeClaudeRow turns one transcript line into chat messages, tool results included (those
// carry a ToolID and are dropped from pages once attached to their call). offset only feeds the
// id of a row that has no uuid.
func normalizeClaudeRow(line []byte, sessionID string, offset int64) ([]Message, error) {
	var raw cRow
	if err := json.Unmarshal(line, &raw); err != nil {
		return nil, err
	}
	baseID := raw.UUID
	if baseID == "" {
		baseID = "claude-" + strconv.FormatInt(offset, 10)
	}
	mk := func(m Message) Message {
		m.SessionID, m.Provider = sessionID, ProviderClaude
		if m.Timestamp == "" {
			m.Timestamp = raw.Timestamp
		}
		return m
	}
	var out []Message

	// A message steered into a running turn is a queued_command attachment: it reads as a user turn.
	if raw.Type == "attachment" {
		a := raw.Attachment
		if a != nil && a.Type == "queued_command" && (a.CommandMode == "" || a.CommandMode == "prompt") && a.Prompt != "" {
			id := a.SourceUUID
			if id == "" {
				id = baseID
			}
			sub := cRow{Type: "user", UUID: id, Timestamp: raw.Timestamp}
			content, _ := json.Marshal(a.Prompt)
			sub.Message = &cMessage{Role: "user", Content: content}
			return finishUser(claudeMessages(&sub, id, mk), nil), nil
		}
		if a != nil {
			if img, path, ok := a.attachedImage(); ok {
				m := Message{ID: baseID + "_image", Kind: KindText, Role: "user", Images: []Image{img}}
				if path != "" {
					p := strings.ReplaceAll(path, "\\", "/")
					m.Files = []File{{Path: p, Name: p[strings.LastIndexByte(p, '/')+1:]}}
				}
				return []Message{mk(m)}, nil
			}
		}
		return nil, nil
	}

	if raw.Type == "system" && (raw.Subtype == "compact_boundary" || raw.Subtype == "status") {
		row := func(content string, c Compaction) []Message {
			return []Message{mk(Message{ID: baseID + "_compact", Kind: KindText, Role: "assistant", Content: content, Compact: &c})}
		}
		if raw.Subtype == "compact_boundary" {
			m := raw.CompactMetaSnake
			if m == nil {
				m = raw.CompactMetaCamel
			}
			if m == nil {
				m = &cCompactMeta{}
			}
			trigger := "auto"
			if m.Trigger == "manual" {
				trigger = "manual"
			}
			pre, post, dur := f2i(m.PreTokens+m.PreTokensC), f2i(m.PostTokens+m.PostTokensC), f2i(m.DurationMs+m.DurationMsC)
			said := []string{"Compacted", trigger}
			if pre > 0 {
				if post > 0 {
					said = append(said, formatTokenCount(pre)+" → "+formatTokenCount(post)+" tokens")
				} else {
					said = append(said, formatTokenCount(pre)+" tokens")
				}
			}
			if dur > 0 {
				said = append(said, formatDuration(dur))
			}
			return row(strings.Join(said, " · "), Compaction{Phase: "done", Trigger: trigger, PreTokens: pre, PostTokens: post, DurationMs: dur}), nil
		}
		if raw.Status == "compacting" {
			return row("Compacting conversation…", Compaction{Phase: "running"}), nil
		}
		if raw.CompactResult == "failed" {
			c := "Compaction failed"
			if raw.CompactError != "" {
				c += ": " + raw.CompactError
			}
			return row(c, Compaction{Phase: "failed", Error: raw.CompactError}), nil
		}
		return nil, nil
	}

	if raw.Message == nil {
		return nil, nil
	}
	out = claudeMessages(&raw, baseID, mk)
	if raw.Message.Role == "user" {
		anchor := raw.UUID
		out = finishUser(out, &anchor)
	}
	return out, nil
}

// finishUser unwraps pasted text and stamps the anchor on user turns.
func finishUser(msgs []Message, anchor *string) []Message {
	for i := range msgs {
		m := &msgs[i]
		if m.Role != "user" {
			continue
		}
		if m.Kind == KindText {
			m.Content = unwrapPasted(m.Content)
			sessionNote(m)
		}
		if anchor != nil && *anchor != "" {
			m.TranscriptAnchorID = *anchor
		}
	}
	return msgs
}

// claudeMessages normalizes the user or assistant message of a row.
func claudeMessages(raw *cRow, baseID string, mk func(Message) Message) []Message {
	msg := raw.Message
	content := bytes.TrimSpace(msg.Content)
	if len(content) == 0 || string(content) == "null" || string(content) == "\"\"" {
		return nil
	}
	var out []Message
	switch msg.Role {
	case "user":
		if raw.IsMeta {
			return nil
		}
		out = claudeUser(raw, baseID, content, mk)
	case "assistant":
		out = claudeAssistant(raw, baseID, content, mk)
	}
	return out
}

func claudeUser(raw *cRow, baseID string, content json.RawMessage, mk func(Message) Message) []Message {
	str, isStr := contentIsString(content)
	var parts []cPart
	if !isStr {
		if content[0] != '[' || json.Unmarshal(content, &parts) != nil {
			return nil
		}
	}

	// A compaction's summary is shown as assistant text.
	var joined string
	if isStr {
		joined = str
	} else {
		var texts []string
		for i := range parts {
			if parts[i].Type == "text" {
				texts = append(texts, parts[i].Text)
			}
		}
		joined = strings.Join(texts, "\n")
	}
	if strings.TrimSpace(joined) != "" && (raw.IsCompactSummary || strings.HasPrefix(joined, string(compactPrefix))) {
		return []Message{mk(Message{ID: baseID, Kind: KindText, Role: "assistant", Content: joined, IsCompactSummary: true})}
	}

	var out []Message
	if !isStr {
		var images []Image
		for i := range parts {
			p := &parts[i]
			if p.Type == "image" && p.Source != nil && p.Source.Type == "base64" && p.Source.Data != nil {
				images = append(images, inlineImage(p.Source.MediaType, *p.Source.Data))
			}
		}
		imagesAttached, filesAttached := false, false
		for i := range parts {
			p := &parts[i]
			switch p.Type {
			case "tool_result":
				m := Message{ID: baseID + "_tr_" + p.ToolUseID, Kind: KindToolResult, ToolID: p.ToolUseID, IsError: p.IsError}
				m.Content = toolContentText(p.Content)
				out = append(out, mk(m))
			case "text":
				if n, ok := notice(p.Text); ok {
					n.ID = baseID + "_text_" + strconv.Itoa(i)
					out = append(out, mk(n))
					continue
				}
				text, files, pathImages := parseAttachments(p.Text)
				if (text != "" || len(files) > 0 || len(pathImages) > 0) && !isInternalContent(text) {
					m := Message{ID: baseID + "_text_" + strconv.Itoa(i), Kind: KindText, Role: "user", Content: text}
					if !imagesAttached && len(images) > 0 {
						m.Images = images
					}
					m.Images = append(m.Images, pathImages...)
					if !filesAttached && len(files) > 0 {
						m.Files = files
					}
					out = append(out, mk(m))
					imagesAttached = true
					filesAttached = filesAttached || len(files) > 0
				}
			}
		}
		if len(out) == 0 {
			if joined != "" && !isInternalContent(joined) {
				out = append(out, mk(Message{ID: baseID + "_text", Kind: KindText, Role: "user", Content: joined, Images: images}))
				imagesAttached = true
			}
		}
		if !imagesAttached && len(images) > 0 {
			out = append(out, mk(Message{ID: baseID + "_images", Kind: KindText, Role: "user", Images: images}))
		}
		return out
	}

	// A plain string.
	if n, ok := notice(str); ok {
		n.ID = baseID
		return []Message{mk(n)}
	}
	if cmdName, ok1 := extractTagged(str, "command-name"); ok1 || hasTag(str, "command-message") || hasTag(str, "command-args") {
		cmdMsg, _ := extractTagged(str, "command-message")
		cmdArgs, _ := extractTagged(str, "command-args")
		base := strings.TrimSpace(cmdName)
		if base == "" {
			base = strings.TrimSpace(cmdMsg)
		}
		// GodCLI's own effort switch: a status line with the level, not a message from the person.
		if strings.TrimPrefix(strings.TrimSpace(cmdName), "/") == "effort" {
			if lvl := strings.TrimSpace(cmdArgs); lvl != "" {
				return []Message{mk(Message{ID: baseID, Kind: KindTaskNotification, Summary: "effort " + lvl, Status: "effort", Content: lvl})}
			}
		}
		if base != "" {
			display := base
			if a := strings.TrimSpace(cmdArgs); a != "" {
				display += " " + a
			}
			return []Message{mk(Message{ID: baseID, Kind: KindText, Role: "user", Content: display,
				CommandName: cmdName, CommandMessage: cmdMsg, CommandArgs: cmdArgs, IsLocalCommand: true})}
		}
		return nil
	}
	if stdout, ok := extractTagged(str, "local-command-stdout"); ok {
		if t := strings.TrimSpace(stripANSI(stdout)); t != "" && !strings.HasPrefix(t, "Set effort level to") {
			return []Message{mk(Message{ID: baseID, Kind: KindText, Role: "assistant", Content: t, IsLocalCommandStdout: true})}
		}
		return nil
	}
	text, files, images := parseAttachments(str)
	if (text != "" || len(files) > 0 || len(images) > 0) && !isInternalContent(text) {
		return []Message{mk(Message{ID: baseID, Kind: KindText, Role: "user", Content: text, Files: files, Images: images})}
	}
	return nil
}

func hasTag(s, tag string) bool { _, ok := extractTagged(s, tag); return ok }

// toolContentText is a tool result's content as text: a string as is, anything else as its JSON.
func toolContentText(c json.RawMessage) string {
	c = bytes.TrimSpace(c)
	if len(c) == 0 {
		return ""
	}
	if s, ok := contentIsString(c); ok {
		return s
	}
	return string(c)
}

func claudeAssistant(raw *cRow, baseID string, content json.RawMessage, mk func(Message) Message) []Message {
	msg := raw.Message
	model := validModel(msg.Model)
	var out []Message
	if s, ok := contentIsString(content); ok {
		if s != "" {
			out = append(out, mk(Message{ID: baseID, Kind: KindText, Role: "assistant", Content: s, Model: model}))
		}
	} else if content[0] == '[' {
		var parts []cPart
		if json.Unmarshal(content, &parts) != nil {
			return nil
		}
		for i := range parts {
			p := &parts[i]
			id := baseID + "_" + strconv.Itoa(i)
			switch {
			case p.Type == "text" && p.Text != "":
				out = append(out, mk(Message{ID: id, Kind: KindText, Role: "assistant", Content: p.Text, Model: model}))
			case p.Type == "tool_use":
				out = append(out, mk(Message{ID: id, Kind: KindToolUse, ToolName: p.Name, ToolInput: p.Input, ToolID: p.ID}))
			case p.Type == "thinking" && raw.ThinkingDisplay == "updates" && strings.TrimSpace(p.Thinking) != "":
				out = append(out, mk(Message{ID: id, Kind: KindText, Role: "assistant", Content: strings.TrimSpace(p.Thinking), Model: model}))
			case p.Type == "thinking" && p.Thinking != "":
				out = append(out, mk(Message{ID: id, Kind: KindThinking, Content: p.Thinking}))
			}
		}
	}
	if u := msg.Usage; u != nil && model != "" {
		usage := Usage{f2i(u.In), f2i(u.Out), f2i(u.CR), f2i(u.CC)}
		rid := msg.ID
		if rid == "" {
			rid = baseID
		}
		for i := range out {
			cp := usage
			out[i].ResponseUsage, out[i].ResponseUsageID = &cp, rid
		}
	}
	return out
}

// consolidateUsage leaves each API response's final usage on exactly one message: its last text,
// else its last block.
func consolidateUsage(msgs []Message) {
	byID := map[string][]int{}
	var order []string
	for i := range msgs {
		if msgs[i].ResponseUsage != nil && msgs[i].ResponseUsageID != "" {
			id := msgs[i].ResponseUsageID
			if _, ok := byID[id]; !ok {
				order = append(order, id)
			}
			byID[id] = append(byID[id], i)
		}
	}
	for _, id := range order {
		idx := byID[id]
		final := msgs[idx[len(idx)-1]].ResponseUsage
		carrier := idx[len(idx)-1]
		for j := len(idx) - 1; j >= 0; j-- {
			if msgs[idx[j]].Kind == KindText {
				carrier = idx[j]
				break
			}
		}
		for _, i := range idx {
			if i != carrier {
				msgs[i].ResponseUsage, msgs[i].ResponseUsageID = nil, ""
			}
		}
		msgs[carrier].ResponseUsage = final
	}
}

// claudeResult is the part of a user row that answers one tool call.
type claudeResult struct {
	content       string
	isError       bool
	toolUseResult json.RawMessage
	timestamp     string
	agentID       string // toolUseResult.agentId: the subagent a Task/Agent call started
}

// agentIDOf reads the top-level agentId of a structured tool result.
func agentIDOf(r json.RawMessage) string {
	r = bytes.TrimSpace(r)
	if len(r) == 0 || r[0] != '{' {
		return ""
	}
	id := ""
	eachField(r, func(k, v []byte) bool {
		if string(k) == "agentId" {
			id = rawStr(v)
			return false
		}
		return true
	})
	return id
}

// claudeResultsIn extracts the tool results of a user row, keyed by tool_use_id.
func claudeResultsIn(line []byte) map[string]claudeResult {
	var raw struct {
		Timestamp     string          `json:"timestamp"`
		ToolUseResult json.RawMessage `json:"toolUseResult"`
		Message       *cMessage       `json:"message"`
	}
	if json.Unmarshal(line, &raw) != nil || raw.Message == nil || raw.Message.Role != "user" {
		return nil
	}
	c := bytes.TrimSpace(raw.Message.Content)
	if len(c) == 0 || c[0] != '[' {
		return nil
	}
	var parts []cPart
	if json.Unmarshal(c, &parts) != nil {
		return nil
	}
	var out map[string]claudeResult
	agentID := agentIDOf(raw.ToolUseResult)
	for i := range parts {
		p := &parts[i]
		if p.Type != "tool_result" || p.ToolUseID == "" {
			continue
		}
		if out == nil {
			out = map[string]claudeResult{}
		}
		out[p.ToolUseID] = claudeResult{
			content: toolContentText(p.Content), isError: p.IsError,
			toolUseResult: raw.ToolUseResult, timestamp: raw.Timestamp, agentID: agentID,
		}
	}
	return out
}
