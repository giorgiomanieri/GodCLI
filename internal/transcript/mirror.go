package transcript

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
)

// The providers GodCLI reads through a mirror: their own history is a database
// (Cursor's store.db, OpenCode's opencode.db), so GodCLI writes each session as a
// JSONL file of already normalized messages and reads it like the others.
const (
	// ProviderCursor is the Cursor Agent CLI (~/.cursor/chats/<hash>/<id>/store.db).
	ProviderCursor Provider = "cursor"
	// ProviderOpenCode is OpenCode (~/.local/share/opencode/opencode.db).
	ProviderOpenCode Provider = "opencode"
	// ProviderStrata is Strata's agent (DeepSeek Harness); GodCLI writes its mirror from the run events.
	ProviderStrata Provider = "strata"
	// ProviderOllama is GodCLI's own agent loop on an Ollama model.
	ProviderOllama Provider = "ollama"
	// ProviderAPI is GodCLI's own agent loop on a model of an OpenAI-compatible API.
	ProviderAPI Provider = "api"
)

// mirrorType is the "type" of a mirror's first line.
const mirrorType = "godcli_mirror"

// IsMirrored reports whether a provider's transcripts are GodCLI mirrors.
func IsMirrored(p Provider) bool {
	return p == ProviderCursor || p == ProviderOpenCode || p == ProviderStrata || p == ProviderOllama || p == ProviderAPI
}

// MirrorHeader is the first line of a mirror: what the session is.
type MirrorHeader struct {
	Provider       Provider    `json:"provider"`
	SessionID      string      `json:"sessionId"`
	Cwd            string      `json:"cwd"`
	Title          string      `json:"title"`
	Model          string      `json:"model,omitempty"`
	FirstTimestamp string      `json:"firstTimestamp"`
	LastTimestamp  string      `json:"lastTimestamp"`
	Context        *TokenUsage `json:"context,omitempty"`
}

type mirrorLine struct {
	Type    string   `json:"type"`
	Message *Message `json:"message,omitempty"`
	MirrorHeader
}

// EncodeMirror is the content of a mirror file.
func EncodeMirror(h MirrorHeader, msgs []Message) []byte {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(mirrorLine{Type: mirrorType, MirrorHeader: h})
	for i := range msgs {
		m := msgs[i]
		m.SessionID, m.Provider = h.SessionID, h.Provider
		if m.ToolResult != nil {
			r := *m.ToolResult
			r.Content = truncateChars(r.Content)
			m.ToolResult = &r
		}
		_ = enc.Encode(struct {
			Type    string   `json:"type"`
			Message *Message `json:"message"`
		}{"message", &m})
	}
	return buf.Bytes()
}

// WriteMirror writes a mirror file when its content changed (atomically: a reader
// sees the old file or the new one). It reports whether it wrote.
func WriteMirror(path string, h MirrorHeader, msgs []Message) (bool, error) {
	data := EncodeMirror(h, msgs)
	if cur, err := os.ReadFile(path); err == nil && bytes.Equal(cur, data) {
		return false, nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return false, err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".mirror-*")
	if err != nil {
		return false, err
	}
	_, werr := tmp.Write(data)
	cerr := tmp.Close()
	if werr != nil || cerr != nil {
		os.Remove(tmp.Name())
		return false, errorsJoin(werr, cerr)
	}
	if err := os.Rename(tmp.Name(), path); err != nil {
		os.Remove(tmp.Name())
		return false, err
	}
	return true, nil
}

func errorsJoin(a, b error) error {
	if a != nil {
		return a
	}
	return b
}

// mirrorProvider reads the provider of a mirror's first line ("" when it is not one).
func mirrorProvider(first []byte) Provider {
	var l mirrorLine
	if json.Unmarshal(first, &l) != nil || l.Type != mirrorType || !IsMirrored(l.Provider) {
		return ""
	}
	return l.Provider
}

// classifyMirror counts one message for each message line.
func (ix *Index) classifyMirror(line []byte, r *row) {
	if bytes.Contains(line[:min(len(line), 40)], []byte(`"type":"message"`)) {
		r.kind = rkConv
		r.msgs = 1
	}
}

func normalizeMirrorLine(line []byte, sessionID string, provider Provider) ([]Message, error) {
	var l mirrorLine
	if err := json.Unmarshal(line, &l); err != nil {
		return nil, err
	}
	if l.Type != "message" || l.Message == nil {
		return nil, nil
	}
	m := *l.Message
	m.SessionID, m.Provider = sessionID, provider
	return []Message{m}, nil
}

func metaMirror(m *Meta, head [][]byte) {
	if len(head) == 0 {
		return
	}
	var l mirrorLine
	if json.Unmarshal(head[0], &l) != nil {
		return
	}
	h := l.MirrorHeader
	m.Provider = h.Provider
	if h.SessionID != "" {
		m.SessionID = h.SessionID
	}
	m.Cwd, m.Title, m.Model = h.Cwd, tidyTitle(h.Title), h.Model
	m.FirstTimestamp, m.LastTimestamp = h.FirstTimestamp, h.LastTimestamp
}

func mirrorSearchText(line []byte) []string {
	if !bytes.Contains(line[:min(len(line), 40)], []byte(`"type":"message"`)) {
		return nil
	}
	var l mirrorLine
	if json.Unmarshal(line, &l) != nil || l.Message == nil || l.Message.Kind != KindText {
		return nil
	}
	return []string{strings.TrimSpace(l.Message.Content)}
}

// mirrorContext is the context usage the mirror's header records.
func (ix *Index) mirrorContext(f *os.File, page *Page) {
	if len(ix.rows) == 0 {
		return
	}
	line, err := ix.readLineAt(f, 0)
	if err != nil {
		return
	}
	var l mirrorLine
	if json.Unmarshal(line, &l) == nil && l.Context != nil {
		page.Context = l.Context
		page.TokenUsage = l.Context
	}
}
