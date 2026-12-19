package transcript

import (
	"bufio"
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"
)

const (
	metaHeadLines    = 400
	metaHeadMaxLine  = 8 << 20
	metaTailWindow   = 1 << 20
	metaTailMaxBytes = 32 << 20
	titleMaxRunes    = 120
)

// ReadMeta reads the session id, project path, title, first and last timestamps and model of a
// transcript from the first lines and the last megabytes of the file, never the whole of it. The
// title is the last custom title (/rename), else the AI title, else the last prompt, else the first
// user prompt; one written outside both windows is missed.
func ReadMeta(path string) (Meta, error) {
	f, err := os.Open(path)
	if err != nil {
		return Meta{}, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return Meta{}, err
	}
	m := Meta{SessionID: strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))}

	head, err := readHead(f)
	if err != nil {
		return m, err
	}
	m.Provider = ProviderClaude
	if len(head) > 0 {
		if p := detectProvider(head[0]); p == ProviderCodex {
			m.Provider = ProviderCodex
		} else if IsMirrored(p) {
			metaMirror(&m, head)
			return m, nil
		}
	}
	var tail [][]byte
	for win := int64(metaTailWindow); ; win *= 2 {
		tail, err = readTail(f, st.Size(), win)
		if err != nil {
			return m, err
		}
		if len(tail) > 0 || win >= st.Size() || win >= metaTailMaxBytes {
			break
		}
	}
	if m.Provider == ProviderCodex {
		metaCodex(&m, head, tail)
	} else {
		metaClaude(&m, head, tail)
	}
	return m, nil
}

// readHead returns up to metaHeadLines complete lines from the start of the file.
func readHead(f *os.File) ([][]byte, error) {
	rd := bufio.NewReaderSize(f, 64<<10)
	var out [][]byte
	for len(out) < metaHeadLines {
		var line []byte
		for {
			chunk, err := rd.ReadSlice('\n')
			if len(line)+len(chunk) <= metaHeadMaxLine {
				line = append(line, chunk...)
			}
			if err == nil {
				break
			}
			if errors.Is(err, bufio.ErrBufferFull) {
				continue
			}
			if errors.Is(err, io.EOF) {
				return out, nil // a last line without newline may be half-written
			}
			return out, err
		}
		if t := bytes.TrimSpace(line); len(t) > 0 {
			out = append(out, t)
		}
	}
	return out, nil
}

// readTail returns the complete lines inside the last window bytes, oldest first.
func readTail(f *os.File, size, window int64) ([][]byte, error) {
	start := max(0, size-window)
	buf := make([]byte, size-start)
	if _, err := f.ReadAt(buf, start); err != nil && !errors.Is(err, io.EOF) {
		return nil, err
	}
	if start > 0 { // the first line is cut
		i := bytes.IndexByte(buf, '\n')
		if i < 0 {
			return nil, nil
		}
		buf = buf[i+1:]
	}
	var out [][]byte
	for len(buf) > 0 {
		i := bytes.IndexByte(buf, '\n')
		if i < 0 {
			break // half-written last line
		}
		if t := bytes.TrimSpace(buf[:i]); len(t) > 0 {
			out = append(out, t)
		}
		buf = buf[i+1:]
	}
	return out, nil
}

func tidyTitle(s string) string {
	// A title is plain text: markdown emphasis and code marks would show as symbols.
	s = strings.NewReplacer("**", "", "__", "", "`", "").Replace(s)
	s = strings.Join(strings.Fields(s), " ")
	if utf8.RuneCountInString(s) > titleMaxRunes {
		s = string([]rune(s)[:titleMaxRunes])
	}
	return s
}

// rawStr returns the unescaped string held by a raw JSON string value.
func rawStr(v []byte) string {
	if s, ok := strInner(v); ok {
		if bytes.IndexByte(s, '\\') < 0 {
			return string(s)
		}
		return unquote(v)
	}
	return ""
}

func firstTimestamp(line []byte) string {
	ts := ""
	eachField(line, func(k, v []byte) bool {
		if string(k) == "timestamp" {
			ts = rawStr(v)
			return false
		}
		return true
	})
	return ts
}

func metaClaude(m *Meta, head, tail [][]byte) {
	var custom, ai, lastPrompt, firstPrompt, model string
	visit := func(line []byte, inHead bool) {
		var typ, sid, cwd, branch, customT, aiT, lastP string
		var msg []byte
		eachField(line, func(k, v []byte) bool {
			switch string(k) {
			case "type":
				typ = rawStr(v)
			case "sessionId":
				sid = rawStr(v)
			case "cwd":
				cwd = rawStr(v)
			case "gitBranch":
				branch = rawStr(v)
			case "customTitle":
				customT = rawStr(v)
			case "aiTitle":
				aiT = rawStr(v)
			case "lastPrompt":
				lastP = rawStr(v)
			case "message":
				msg = v
			}
			return true
		})
		if sid != "" && sid != m.SessionID {
			return
		}
		if inHead && cwd != "" && m.Cwd == "" {
			m.Cwd, m.GitBranch = cwd, branch
		}
		switch typ {
		case "custom-title":
			if strings.TrimSpace(customT) != "" {
				custom = customT
			}
		case "ai-title":
			if strings.TrimSpace(aiT) != "" {
				ai = aiT
			}
		case "last-prompt":
			if strings.TrimSpace(lastP) != "" {
				lastPrompt = lastP
			}
		case "assistant":
			eachField(msg, func(k, v []byte) bool {
				if string(k) == "model" {
					if mm := validModel(rawStr(v)); mm != "" {
						model = mm
					}
					return false
				}
				return true
			})
		case "user":
			if inHead && firstPrompt == "" {
				if msgs, err := normalizeClaudeRow(line, m.SessionID, 0); err == nil {
					for _, x := range msgs {
						if x.Kind == KindText && x.Role == "user" && !x.IsLocalCommand && strings.TrimSpace(x.Content) != "" {
							firstPrompt = x.Content
							break
						}
					}
				}
			}
		}
	}
	for _, l := range head {
		if m.FirstTimestamp == "" {
			m.FirstTimestamp = firstTimestamp(l)
		}
		visit(l, true)
	}
	headModel := model
	model = ""
	for _, l := range tail {
		visit(l, false)
	}
	if model == "" {
		model = headModel
	}
	m.Model = model
	for i := len(tail) - 1; i >= 0 && m.LastTimestamp == ""; i-- {
		m.LastTimestamp = firstTimestamp(tail[i])
	}
	if m.LastTimestamp == "" {
		for i := len(head) - 1; i >= 0 && m.LastTimestamp == ""; i-- {
			m.LastTimestamp = firstTimestamp(head[i])
		}
	}
	switch {
	case custom != "":
		m.Title = custom
	case ai != "":
		m.Title = ai
	case lastPrompt != "":
		m.Title = lastPrompt
	default:
		m.Title = firstPrompt
	}
	m.Title = tidyTitle(m.Title)
}

func metaCodex(m *Meta, head, tail [][]byte) {
	var firstPrompt, lastAnswer, model string
	for _, line := range head {
		if m.FirstTimestamp == "" {
			m.FirstTimestamp = firstTimestamp(line)
		}
		var l xLine
		if json2(line, &l) != nil {
			continue
		}
		switch l.Type {
		case "session_meta":
			var p struct {
				ID           string `json:"id"`
				Cwd          string `json:"cwd"`
				ThreadSource string `json:"thread_source"`
				Source       any    `json:"source"`
			}
			if json2(l.Payload, &p) == nil && m.Cwd == "" {
				if p.ID != "" {
					m.SessionID = p.ID
				}
				m.Cwd = p.Cwd
				if p.ThreadSource == "subagent" {
					m.Subagent = true
				}
				if src, ok := p.Source.(map[string]any); ok {
					if _, has := src["subagent"]; has {
						m.Subagent = true
					}
				}
			}
		case "turn_context":
			var p struct {
				Model string `json:"model"`
			}
			if json2(l.Payload, &p) == nil && p.Model != "" && model == "" {
				model = p.Model
			}
		case "event_msg":
			if firstPrompt == "" {
				if msgs, err := normalizeCodexLine(line, m.SessionID, 0); err == nil {
					for _, x := range msgs {
						if x.Kind == KindText && x.Role == "user" && strings.TrimSpace(x.Content) != "" {
							firstPrompt = x.Content
							break
						}
					}
				}
			}
		}
	}
	tailModel := ""
	for i := len(tail) - 1; i >= 0; i-- {
		line := tail[i]
		if m.LastTimestamp == "" {
			m.LastTimestamp = firstTimestamp(line)
		}
		if tailModel == "" && bytes.Contains(line, []byte(`"turn_context"`)) {
			var l xLine
			var p struct {
				Model string `json:"model"`
			}
			if json2(line, &l) == nil && l.Type == "turn_context" && json2(l.Payload, &p) == nil {
				tailModel = p.Model
			}
		}
		if lastAnswer == "" && bytes.Contains(line, []byte(`"task_complete"`)) {
			var l xLine
			var p struct {
				Type string `json:"type"`
				Last string `json:"last_agent_message"`
			}
			if json2(line, &l) == nil && json2(l.Payload, &p) == nil && p.Type == "task_complete" && strings.TrimSpace(p.Last) != "" {
				lastAnswer = p.Last
			}
		}
	}
	if tailModel != "" {
		model = tailModel
	}
	if m.LastTimestamp == "" {
		m.LastTimestamp = m.FirstTimestamp
	}
	m.Model = model
	if lastAnswer != "" {
		m.Title = tidyTitle(lastAnswer)
	} else {
		m.Title = tidyTitle(firstPrompt)
	}
}
