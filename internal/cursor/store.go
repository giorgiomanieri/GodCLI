package cursor

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/giorgiomanieri/godcli/internal/transcript"
	_ "modernc.org/sqlite" // the "sqlite" driver
)

// maxStoreBytes bounds the blobs read from one chat: a store over this is cut.
const maxStoreBytes = 256 << 20

// chatMessage is one message blob of a chat's store.db.
type chatMessage struct {
	Role    string          `json:"role"`
	Content json.RawMessage `json:"content"`
	Message *struct {
		Role    string          `json:"role"`
		Content json.RawMessage `json:"content"`
	} `json:"message"`
}

type part struct {
	Type       string          `json:"type"`
	Text       string          `json:"text"`
	ToolName   string          `json:"toolName"`
	Name       string          `json:"name"`
	ToolCallID string          `json:"toolCallId"`
	ToolCallX  string          `json:"tool_call_id"`
	ID         string          `json:"id"`
	Args       json.RawMessage `json:"args"`
	Input      json.RawMessage `json:"input"`
	Result     json.RawMessage `json:"result"`
	Output     json.RawMessage `json:"output"`
	IsError    bool            `json:"isError"`
}

// Chat is what a store.db holds: the messages in order and the last model used.
type Chat struct {
	Messages []transcript.Message
	Model    string
	Title    string
}

// openReadOnly opens a SQLite file without ever writing to it.
func openReadOnly(path string) (*sql.DB, error) {
	db, err := sql.Open("sqlite", "file:"+filepath.ToSlash(path)+"?mode=ro&_pragma=busy_timeout(3000)")
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	return db, nil
}

type blob struct {
	rowid int64
	id    string
	data  []byte
}

// ReadStore reads a Cursor chat. Cursor keeps it as content-addressed blobs: JSON
// blobs are the messages, binary blobs are the nodes of a tree that orders them.
func ReadStore(ctx context.Context, path string, base time.Time, sessionID string) (Chat, error) {
	db, err := openReadOnly(path)
	if err != nil {
		return Chat{}, err
	}
	defer db.Close()
	var out Chat
	var meta []byte
	if err := db.QueryRowContext(ctx, "SELECT value FROM meta WHERE key = '0'").Scan(&meta); err == nil {
		out.Model = metaModel(meta)
	}
	rows, err := db.QueryContext(ctx, "SELECT rowid, id, data FROM blobs ORDER BY rowid")
	if err != nil {
		return Chat{}, fmt.Errorf("read the chat: %w", err)
	}
	var blobs []blob
	total := 0
	for rows.Next() {
		var b blob
		if rows.Scan(&b.rowid, &b.id, &b.data) != nil {
			continue
		}
		total += len(b.data)
		if total > maxStoreBytes {
			break
		}
		blobs = append(blobs, b)
	}
	rows.Close()
	ordered := orderMessages(blobs)
	out.Messages = normalize(ordered, base, sessionID)
	for _, m := range out.Messages {
		if m.Kind == transcript.KindText && m.Role == "user" && strings.TrimSpace(m.Content) != "" {
			out.Title = firstLine(m.Content)
			break
		}
	}
	return out, nil
}

// metaModel reads lastUsedModel from the meta row: JSON, or JSON written as hex.
func metaModel(v []byte) string {
	v = bytes.TrimSpace(v)
	if len(v) > 0 && v[0] != '{' {
		if d, err := hex.DecodeString(string(v)); err == nil {
			v = d
		}
	}
	var m struct {
		LastUsedModel string `json:"lastUsedModel"`
	}
	_ = json.Unmarshal(v, &m)
	return m.LastUsedModel
}

// orderMessages puts the JSON message blobs in conversation order: walking the
// tree of binary nodes parents first, a message comes where a node first names it.
func orderMessages(blobs []blob) [][]byte {
	byID := make(map[string]int, len(blobs))
	for i, b := range blobs {
		byID[strings.ToLower(b.id)] = i
	}
	parents := map[int][]int{}
	var nodes []int
	var jsons []int
	for i, b := range blobs {
		if len(b.data) > 0 && b.data[0] == '{' {
			jsons = append(jsons, i)
			continue
		}
		nodes = append(nodes, i)
		d := b.data
		for j := 0; j+34 <= len(d); {
			if d[j] == 0x0a && d[j+1] == 0x20 {
				if p, ok := byID[hex.EncodeToString(d[j+2:j+34])]; ok {
					parents[i] = append(parents[i], p)
					j += 34
					continue
				}
			}
			j++
		}
	}
	// Topological order, parents first.
	seen := map[int]bool{}
	var sorted []int
	var visit func(int, int)
	visit = func(n, depth int) {
		if seen[n] || depth > 10000 {
			return
		}
		seen[n] = true
		for _, p := range parents[n] {
			visit(p, depth+1)
		}
		sorted = append(sorted, n)
	}
	for _, n := range nodes {
		visit(n, 0)
	}
	order := map[int]int{}
	raw := make(map[int][]byte, len(jsons))
	for _, j := range jsons {
		if id, err := hex.DecodeString(blobs[j].id); err == nil && len(id) > 0 {
			raw[j] = id
		}
	}
	next := 0
	for _, n := range sorted {
		if blobs[n].data[0] == '{' {
			continue
		}
		// The messages this node names, in the order it names them.
		type at struct{ j, pos int }
		var found []at
		for _, j := range jsons {
			if _, done := order[j]; done || raw[j] == nil {
				continue
			}
			if pos := bytes.Index(blobs[n].data, raw[j]); pos >= 0 {
				found = append(found, at{j, pos})
			}
		}
		sort.Slice(found, func(a, b int) bool { return found[a].pos < found[b].pos })
		for _, f := range found {
			order[f.j] = next
			next++
		}
	}
	sort.SliceStable(jsons, func(a, b int) bool {
		oa, okA := order[jsons[a]]
		ob, okB := order[jsons[b]]
		switch {
		case okA && okB:
			return oa < ob
		case okA != okB:
			return okA
		}
		return blobs[jsons[a]].rowid < blobs[jsons[b]].rowid
	})
	out := make([][]byte, 0, len(jsons))
	for _, j := range jsons {
		out = append(out, blobs[j].data)
	}
	return out
}

var (
	userQuery   = regexp.MustCompile(`(?s)<user_query>(.*)</user_query>`)
	timestampRe = regexp.MustCompile(`(?s)^\s*<timestamp>.*?</timestamp>\s*`)
	imagesInput = regexp.MustCompile(`(?s)\s*<images_input>(.*?)</images_input>\s*`)
	filesInput  = regexp.MustCompile(`(?s)\s*<files_input>(.*?)</files_input>\s*`)
	listEntry   = regexp.MustCompile(`(?s)\d+\.\s+(.+?)(?:\s+\d+\.\s+|\s*$)`)
	origName    = regexp.MustCompile(`\s*\(original name: ([^)]*)\)\s*$`)
)

// isInternal reports text Cursor adds for itself (user info, system reminders).
func isInternal(s string) bool {
	t := strings.TrimSpace(s)
	return strings.HasPrefix(t, "<user_info>") || strings.HasPrefix(t, "<system_reminder>")
}

// cleanUser is what the user typed: the query without Cursor's wrapping, and the
// files and images GodCLI listed after it.
func cleanUser(s string) (string, []transcript.Image, []transcript.File) {
	if m := userQuery.FindStringSubmatch(s); m != nil {
		s = strings.TrimSpace(m[1])
	} else {
		s = timestampRe.ReplaceAllString(s, "")
	}
	var images []transcript.Image
	var files []transcript.File
	take := func(re *regexp.Regexp, add func(path, name string)) {
		locs := re.FindAllStringSubmatchIndex(s, -1)
		if len(locs) == 0 {
			return
		}
		l := locs[len(locs)-1]
		body := s[l[2]:l[3]]
		for _, e := range listEntry.FindAllStringSubmatch(body, -1) {
			entry := strings.TrimSpace(e[1])
			name := ""
			if n := origName.FindStringSubmatch(entry); n != nil {
				name = n[1]
				entry = strings.TrimSpace(entry[:len(entry)-len(n[0])])
			}
			if entry != "" && !strings.HasPrefix(entry, "The user attached") {
				add(filepath.ToSlash(entry), name)
			}
		}
		s = strings.TrimSpace(s[:l[0]] + "\n" + s[l[1]:])
	}
	take(imagesInput, func(p, _ string) { images = append(images, transcript.Image{Path: p}) })
	take(filesInput, func(p, n string) { files = append(files, transcript.File{Path: p, Name: n}) })
	return strings.TrimSpace(s), images, files
}

func normalize(raw [][]byte, base time.Time, sessionID string) []transcript.Message {
	var out []transcript.Message
	calls := map[string]int{}
	seq := 0
	mk := func(m transcript.Message) {
		seq++
		m.ID = fmt.Sprintf("%s-%d", sessionID, seq)
		m.Timestamp = base.Add(time.Duration(seq) * 100 * time.Millisecond).UTC().Format(time.RFC3339Nano)
		out = append(out, m)
	}
	for _, data := range raw {
		var cm chatMessage
		if json.Unmarshal(data, &cm) != nil {
			continue
		}
		role, content := cm.Role, cm.Content
		if cm.Message != nil {
			role, content = cm.Message.Role, cm.Message.Content
		}
		if role == "system" || len(content) == 0 {
			continue
		}
		var text string
		if json.Unmarshal(content, &text) == nil {
			addText(role, text, mk)
			continue
		}
		var items []json.RawMessage
		if json.Unmarshal(content, &items) != nil {
			continue
		}
		// Plain strings next to each other are one text, a line each.
		var pending []string
		flush := func() {
			if len(pending) > 0 {
				addText(role, strings.Join(pending, "\n"), mk)
				pending = nil
			}
		}
		for _, it := range items {
			var s string
			if json.Unmarshal(it, &s) == nil {
				pending = append(pending, s)
				continue
			}
			flush()
			var p part
			if json.Unmarshal(it, &p) != nil {
				continue
			}
			switch p.Type {
			case "text", "":
				addText(role, p.Text, mk)
			case "reasoning":
				if strings.TrimSpace(p.Text) != "" {
					mk(transcript.Message{Kind: transcript.KindThinking, Role: "assistant", Content: p.Text})
				}
			case "tool-call", "tool_use":
				name := firstOf(p.ToolName, p.Name)
				if name == "ApplyPatch" {
					name = "Edit"
				}
				id := firstOf(p.ToolCallID, p.ToolCallX, p.ID)
				input := p.Args
				if len(input) == 0 {
					input = p.Input
				}
				var s string
				if json.Unmarshal(input, &s) == nil && json.Valid([]byte(s)) {
					input = json.RawMessage(s)
				}
				if len(input) == 0 || !json.Valid(input) {
					input = json.RawMessage("{}")
				}
				mk(transcript.Message{Kind: transcript.KindToolUse, Role: "assistant", ToolName: name, ToolID: id, ToolInput: input})
				if id != "" {
					calls[id] = len(out) - 1
				}
			case "tool-result":
				id := firstOf(p.ToolCallID, p.ToolCallX)
				res := p.Result
				if len(res) == 0 {
					res = p.Output
				}
				r := &transcript.ToolResult{Content: resultText(res), IsError: p.IsError}
				if i, ok := calls[id]; ok && id != "" {
					out[i].ToolResult = r
				} else {
					mk(transcript.Message{Kind: transcript.KindToolResult, ToolResult: r, IsError: p.IsError, Content: r.Content})
				}
			}
		}
		flush()
	}
	return out
}

func addText(role, text string, mk func(transcript.Message)) {
	if isInternal(text) || strings.TrimSpace(text) == "" {
		return
	}
	if role == "user" {
		t, images, files := cleanUser(text)
		if t == "" && len(images) == 0 && len(files) == 0 {
			return
		}
		mk(transcript.Message{Kind: transcript.KindText, Role: "user", Content: t, Images: images, Files: files})
		return
	}
	if role == "assistant" {
		mk(transcript.Message{Kind: transcript.KindText, Role: "assistant", Content: strings.TrimSpace(text)})
	}
}

func resultText(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	var items []struct {
		Text string `json:"text"`
	}
	if json.Unmarshal(raw, &items) == nil && len(items) > 0 {
		var b strings.Builder
		for _, it := range items {
			b.WriteString(it.Text)
		}
		if b.Len() > 0 {
			return b.String()
		}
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

func firstLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i]
	}
	if r := []rune(s); len(r) > 200 {
		s = string(r[:200])
	}
	return s
}
