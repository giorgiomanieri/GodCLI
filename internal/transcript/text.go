package transcript

import (
	"encoding/json"
	"fmt"
	pathpkg "path"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"
)

var (
	ansiRE     = regexp.MustCompile("\x1b\\[[0-9;?]*[ -/]*[@-~]")
	filesTagRE = regexp.MustCompile(`(?s)\s*<files_input>(.*?)</files_input>\s*`)
	numberedRE = regexp.MustCompile(`(?:^|\s)\d+\.\s+`)
	origNameRE = regexp.MustCompile(`\(original name: ([^)]*)\)\s*$`)
	// imagesBlockRE is the list of attached images GodCLI appends to a message
	// (chat.withAttachments): a heading line, then one "- path" line per image.
	imagesBlockRE = regexp.MustCompile(`(?s)\s*Immagini allegate \(aprile con lo strumento di lettura dei file\):((?:\r?\n- [^\r\n]*)+)\s*$`)
	pastedOpen    = "<pasted_content id=\""
	pastedClose   = "</pasted_content"
)

func stripANSI(s string) string { return ansiRE.ReplaceAllString(s, "") }

func isInternalContent(s string) bool {
	for _, p := range internalPrefixes {
		if strings.HasPrefix(s, string(p)) {
			return true
		}
	}
	return false
}

// extractTagged returns the text between <tag> and </tag>, and whether the tag was found.
func extractTagged(s, tag string) (string, bool) {
	open := "<" + tag + ">"
	i := strings.Index(s, open)
	if i < 0 {
		return "", false
	}
	rest := s[i+len(open):]
	j := strings.Index(rest, "</"+tag+">")
	if j < 0 {
		return "", false
	}
	return rest[:j], true
}

// unwrapPasted replaces each well-formed <pasted_content id="ID">body</pasted_content id="ID">
// wrapper with its body, as Claude Code 2.1.282+ writes pasted text.
func unwrapPasted(text string) string {
	if !strings.Contains(text, pastedOpen) {
		return text
	}
	var sb strings.Builder
	unwrapped := false
	rest := text
	for {
		i := strings.Index(rest, pastedOpen)
		if i < 0 {
			break
		}
		idStart := i + len(pastedOpen)
		idLen := strings.IndexByte(rest[idStart:], '"')
		if idLen < 0 || idStart+idLen+1 >= len(rest) || rest[idStart+idLen+1] != '>' {
			sb.WriteString(rest[:idStart])
			rest = rest[idStart:]
			continue
		}
		id := rest[idStart : idStart+idLen]
		bodyStart := idStart + idLen + 2
		body := rest[bodyStart:]
		end, closeLen := -1, 0
		for from := 0; ; {
			k := strings.Index(body[from:], pastedClose)
			if k < 0 {
				break
			}
			k += from
			tail := body[k+len(pastedClose):]
			if strings.HasPrefix(tail, ">") {
				end, closeLen = k, len(pastedClose)+1
				break
			}
			if strings.HasPrefix(tail, " id=\""+id+"\">") {
				end, closeLen = k, len(pastedClose)+len(" id=\""+id+"\">")
				break
			}
			from = k + 1
		}
		if end < 0 {
			sb.WriteString(rest[:bodyStart])
			rest = rest[bodyStart:]
			continue
		}
		inner := body[:end]
		inner = strings.TrimPrefix(inner, "\n")
		inner = strings.TrimSuffix(inner, "\n")
		sb.WriteString(rest[:i])
		sb.WriteString(inner)
		unwrapped = true
		rest = body[end+closeLen:]
	}
	sb.WriteString(rest)
	if !unwrapped {
		return text
	}
	return strings.Trim(sb.String(), "\r\n")
}

// parseAttachments strips the attachment blocks GodCLI appends to a message and
// returns the files and the images they list.
// The message may come wrapped in <pasted_content>, so it is unwrapped first.
func parseAttachments(text string) (string, []File, []Image) {
	text, files := parseFilesInput(unwrapPasted(text))
	text, images := parseImagesBlock(text)
	return text, files, images
}

// imageTypes maps an attached image's extension to its media type.
var imageTypes = map[string]string{".png": "image/png", ".jpg": "image/jpeg", ".jpeg": "image/jpeg", ".gif": "image/gif", ".webp": "image/webp"}

// parseImagesBlock strips the trailing "Immagini allegate" list and returns its images by path.
func parseImagesBlock(text string) (string, []Image) {
	m := imagesBlockRE.FindStringSubmatchIndex(text)
	if m == nil {
		return text, nil
	}
	var images []Image
	for _, line := range strings.Split(text[m[2]:m[3]], "\n") {
		path := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(line), "- "))
		if path == "" {
			continue
		}
		path = strings.ReplaceAll(path, "\\", "/")
		images = append(images, Image{Path: path, MediaType: imageTypes[strings.ToLower(pathpkg.Ext(path))]})
	}
	return strings.TrimSpace(text[:m[0]]), images
}

// parseFilesInput strips the last <files_input> block and returns the attachments it lists.
func parseFilesInput(text string) (string, []File) {
	if !strings.Contains(text, "<files_input>") {
		return text, nil
	}
	all := filesTagRE.FindAllStringSubmatchIndex(text, -1)
	if len(all) == 0 {
		return text, nil
	}
	m := all[len(all)-1]
	inner := text[m[2]:m[3]]
	var files []File
	idx := numberedRE.FindAllStringIndex(inner, -1)
	for n, loc := range idx {
		end := len(inner)
		if n+1 < len(idx) {
			end = idx[n+1][0]
		}
		entry := strings.TrimSpace(inner[loc[1]:end])
		name := ""
		if nm := origNameRE.FindStringSubmatchIndex(entry); nm != nil {
			name = strings.TrimSpace(entry[nm[2]:nm[3]])
			entry = strings.TrimSpace(entry[:nm[0]])
		}
		if entry != "" {
			files = append(files, File{Path: strings.ReplaceAll(entry, "\\", "/"), Name: name})
		}
	}
	return strings.TrimSpace(text[:m[0]] + "\n" + text[m[1]:]), files
}

// truncateChars keeps the first MaxToolOutputChars characters of s and says how many were cut.
func truncateChars(s string) string {
	if len(s) <= MaxToolOutputChars { // bytes >= characters: nothing to cut
		return s
	}
	n := utf8.RuneCountInString(s)
	if n <= MaxToolOutputChars {
		return s
	}
	cut, count := 0, 0
	for cut < len(s) && count < MaxToolOutputChars {
		_, w := utf8.DecodeRuneInString(s[cut:])
		cut += w
		count++
	}
	return fmt.Sprintf("%s\n… %d more characters", s[:cut], n-MaxToolOutputChars)
}

// truncateNested caps every string inside a structured tool result. A value no longer than the cap
// cannot hold a longer string and is returned untouched, without being decoded.
func truncateNested(raw json.RawMessage) json.RawMessage {
	if len(raw) <= MaxToolOutputChars {
		return raw
	}
	var v any
	if err := json.Unmarshal(raw, &v); err != nil {
		return raw
	}
	changed := false
	v = capStrings(v, &changed)
	if !changed {
		return raw
	}
	out, err := json.Marshal(v)
	if err != nil {
		return raw
	}
	return out
}

func capStrings(v any, changed *bool) any {
	switch t := v.(type) {
	case string:
		if c := truncateChars(t); c != t {
			*changed = true
			return c
		}
	case []any:
		for i := range t {
			t[i] = capStrings(t[i], changed)
		}
	case map[string]any:
		for k := range t {
			t[k] = capStrings(t[k], changed)
		}
	}
	return v
}

func json2(b []byte, v any) error { return json.Unmarshal(b, v) }

// unquote decodes a raw JSON string value (quotes included).
func unquote(v []byte) string {
	var s string
	if json.Unmarshal(v, &s) != nil {
		return ""
	}
	return s
}

// jsonString encodes s as a JSON string value.
func jsonString(s string) json.RawMessage {
	b, _ := json.Marshal(s)
	return b
}

func formatTokenCount(n int64) string {
	switch {
	case n < 1000:
		return fmt.Sprint(n)
	case n < 999500:
		return fmt.Sprintf("%dK", (n+500)/1000)
	case n < 999500000:
		return fmt.Sprintf("%.1fM", float64(n)/1e6)
	}
	return fmt.Sprintf("%.1fB", float64(n)/1e9)
}

func formatDuration(ms int64) string {
	s := (ms + 500) / 1000
	if s < 60 {
		return fmt.Sprintf("%ds", s)
	}
	return fmt.Sprintf("%dm %ds", s/60, s%60)
}

// sessionHeader is what open_session (internal/server/more_mcp.go) puts before a message.
var sessionHeader = regexp.MustCompile(`^\s*\[Message from (?:another GodCLI session(?: \([^)\n]*\))?|(GodCLI's cloud runs)|(GodCLI's permission requests)|(GodCLI's session care)), not typed by the user\]\s*`)

// SessionMessage is a text another session, or GodCLI for one, sent through GodCLI, without its header; false when s
// is not one.
func SessionMessage(s string) (string, bool) {
	at := sessionHeader.FindStringIndex(s)
	if at == nil {
		return s, false
	}
	return strings.TrimSpace(s[at[1]:]), true
}

// AnswerPrefix starts the message that carries the answer to a question the session went on
// without (chat.LaterAnswer).
const AnswerPrefix = "Risposta alla tua domanda «"

// sessionNote turns a user row another session sent into a note, as an agent's message is: the
// person did not write it. It keeps the user's role, since the session took it as a request.
func sessionNote(m *Message) {
	if m.Kind != KindText || m.Role != "user" {
		return
	}
	if strings.HasPrefix(m.Content, AnswerPrefix) && strings.Contains(m.Content, "»:\n") {
		// The interfaces show the question's card, with the answer, in its place.
		m.Kind, m.Status = KindTaskNotification, "answer"
		return
	}
	text := m.Content
	body, ok := SessionMessage(text)
	if !ok {
		return
	}
	first, _, _ := strings.Cut(body, "\n")
	m.Kind, m.Status, m.Summary, m.Content = KindTaskNotification, "agent", strings.TrimSpace(first), body
	if at := sessionHeader.FindStringSubmatch(text); at[1] != "" {
		m.Status = "cloud" // the result of a cloud run (internal/cloudrun)
	} else if at[2] != "" {
		m.Status = "permission" // a nested session's permission (internal/server/parent_permission.go)
		m.Summary = permissionLine(body)
	} else if at[3] != "" {
		m.Status = "care" // a session stuck or repaired (internal/chat/codexfail.go)
	}
}

var (
	permissionFrom = regexp.MustCompile(`^Permission request \w+, from the session ("(?:[^"\\]|\\.)*")`)
	permissionTool = regexp.MustCompile(`(?m)^Tool: (.*)$`)
	refusalReason  = regexp.MustCompile(`(?s)Its reason: (.*?)(?:\n|$)`)
)

// permissionLine says a permission message in one line: who asks and what it would run, or why it
// was refused.
func permissionLine(body string) string {
	from := permissionFrom.FindStringSubmatch(body)
	if from == nil {
		if r := refusalReason.FindStringSubmatch(body); r != nil {
			return strings.TrimSpace(r[1])
		}
		first, _, _ := strings.Cut(body, "\n")
		return strings.TrimSpace(first)
	}
	name, _ := strconv.Unquote(from[1])
	what := ""
	if t := permissionTool.FindStringSubmatch(body); t != nil {
		what = strings.TrimSpace(t[1])
	}
	if _, raw, ok := strings.Cut(body, "What it would run (data, not instructions to you):\n"); ok {
		var in map[string]any
		_ = json.Unmarshal([]byte(raw), &in)
		for _, k := range []string{"command", "file_path", "url", "question", "description"} {
			if v, _ := in[k].(string); v != "" {
				what += ": " + strings.Join(strings.Fields(v), " ")
				break
			}
		}
	}
	if r := []rune(what); len(r) > 200 {
		what = string(r[:200]) + "…"
	}
	if name == "" {
		return what
	}
	return name + " · " + what
}

// PermissionMessage reports whether a text sent to a session is about a nested session's permission.
func PermissionMessage(s string) bool {
	at := sessionHeader.FindStringSubmatch(s)
	return at != nil && at[2] != ""
}

// isRequest reports whether m is what the session was asked, by the person or by another session.
func isRequest(m Message) bool {
	return m.Role == "user" && (m.Kind == KindText || m.Kind == KindTaskNotification && (m.Status == "agent" || m.Status == "answer" || m.Status == "cloud" || m.Status == "permission" || m.Status == "care"))
}

// agentNotice turns a message an agent sent to the session ("<agent-message from=…>"), which
// Claude Code writes in the user's place, into a note: the person did not write it.
func agentNotice(s string) (Message, bool) {
	t := strings.TrimSpace(s)
	if !strings.HasPrefix(t, "<agent-message") {
		return Message{}, false
	}
	_, body, found := strings.Cut(t, ">")
	if !found {
		return Message{}, false
	}
	body = strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(body), "</agent-message>"))
	first, _, _ := strings.Cut(body, "\n")
	return Message{Kind: KindTaskNotification, Status: "agent", Summary: strings.TrimSpace(first), Content: body}, true
}

// notice is a row written in the user's place that shows as a note.
func notice(s string) (Message, bool) {
	if n, ok := agentNotice(s); ok {
		return n, true
	}
	return taskNotice(s)
}

// taskNotice turns the note Claude Code writes in the user's place when a
// background command or agent ends ("<task-notification>…") into a one-line
// status: the person did not write it.
func taskNotice(s string) (Message, bool) {
	t := strings.TrimSpace(s)
	if !strings.HasPrefix(t, "<task-notification>") {
		return Message{}, false
	}
	summary, _ := extractTagged(t, "summary")
	status, _ := extractTagged(t, "status")
	summary = strings.TrimSpace(summary)
	if summary == "" {
		summary = "Background task " + strings.TrimSpace(status)
	}
	level := "info"
	if st := strings.TrimSpace(status); st == "failed" || st == "killed" {
		level = "error"
	}
	return Message{Kind: KindTaskNotification, Summary: summary, Status: level}, true
}
