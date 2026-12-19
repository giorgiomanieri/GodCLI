package transcript

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"
)

// searchMaxLine is the longest line read for search text: longer ones carry pictures or tool output.
const searchMaxLine = 8 << 20

// SearchText returns the text of the user and assistant turns of a transcript, oldest first, one
// turn per line, cut at maxBytes. Tool calls, tool output, thinking and injected notes are left
// out. The file is streamed; only the rows that can hold a turn are decoded.
func SearchText(path string, provider Provider, sessionID string, maxBytes int) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	if sessionID == "" {
		sessionID = strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
	}
	ix := &Index{maxLine: searchMaxLine, provider: provider}
	rd := bufio.NewReaderSize(f, readBufferBytes)
	var sb strings.Builder
	add := func(s string) bool {
		s = strings.TrimSpace(s)
		if s == "" {
			return true
		}
		if sb.Len() > 0 {
			sb.WriteByte('\n')
		}
		if room := maxBytes - sb.Len(); len(s) > room {
			s = s[:max(room, 0)]
			for len(s) > 0 && !utf8.ValidString(s) {
				s = s[:len(s)-1]
			}
			sb.WriteString(s)
			return false
		}
		sb.WriteString(s)
		return sb.Len() < maxBytes
	}
	for {
		l, err := ix.readLine(rd)
		if err != nil {
			if errors.Is(err, io.EOF) {
				break
			}
			return sb.String(), err
		}
		data := bytes.TrimSpace(l.data)
		if l.tooLong || len(data) == 0 || data[0] != '{' {
			continue
		}
		if ix.provider == "" {
			ix.provider = detectProvider(data)
		}
		var texts []string
		if IsMirrored(ix.provider) {
			texts = mirrorSearchText(data)
		} else if ix.provider == ProviderCodex {
			texts = codexSearchText(data, sessionID)
		} else {
			texts = claudeSearchText(data, sessionID)
		}
		for _, t := range texts {
			if !add(t) {
				return sb.String(), nil
			}
		}
	}
	return sb.String(), nil
}

// claudeSearchText is the text of one Claude row: what the user typed, or the answer's text blocks.
func claudeSearchText(line []byte, sessionID string) []string {
	p, ok := probeClaude(line)
	if !ok || string(p.sessionID) != sessionID || p.isSidechain || !p.hasMessage {
		return nil
	}
	switch string(p.typ) {
	case "user":
		msgs, err := normalizeClaudeRow(line, sessionID, 0)
		if err != nil {
			return nil
		}
		var out []string
		for _, m := range msgs {
			if m.Kind == KindText && m.Role == "user" && !m.IsLocalCommand {
				out = append(out, m.Content)
			}
		}
		return out
	case "assistant":
		var msg struct {
			Model   string          `json:"model"`
			Content json.RawMessage `json:"content"`
		}
		if json.Unmarshal(p.message, &msg) != nil {
			return nil
		}
		if s, ok := contentIsString(msg.Content); ok {
			return []string{s}
		}
		var parts []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		}
		if json.Unmarshal(msg.Content, &parts) != nil {
			return nil
		}
		var out []string
		for _, part := range parts {
			if part.Type == "text" {
				out = append(out, part.Text)
			}
		}
		return out
	}
	return nil
}

// codexSearchText is the text of one rollout line: a user message or an assistant message.
func codexSearchText(line []byte, sessionID string) []string {
	var typ, ptyp string
	eachField(line, func(k, v []byte) bool {
		switch string(k) {
		case "type":
			s, _ := strInner(v)
			typ = string(s)
		case "payload":
			eachField(v, func(k, v []byte) bool {
				if string(k) == "type" {
					s, _ := strInner(v)
					ptyp = string(s)
					return false
				}
				return true
			})
		}
		return true
	})
	switch {
	case typ == "event_msg" && (ptyp == "user_message" || ptyp == "item_completed"):
	case typ == "response_item" && ptyp == "message":
	default:
		return nil
	}
	msgs, err := normalizeCodexLine(line, sessionID, 0)
	if err != nil {
		return nil
	}
	var out []string
	for _, m := range msgs {
		if m.Kind == KindText && (m.Role == "user" || m.Role == "assistant") {
			out = append(out, m.Content)
		}
	}
	return out
}
