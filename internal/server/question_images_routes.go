package server

import (
	"bufio"
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/giorgiomanieri/godcli/internal/chat"
	"github.com/giorgiomanieri/godcli/internal/coda"
)

// answerSessions says how to answer a message that open_session brought.
const answerSessions = "A prompt that starts with \"[Message from another GodCLI session (provider id)\" comes from that session: when it needs an answer, send it with open_session to that provider and sessionId. "

// CodexSessionsPrompt is OpenSessionsPrompt for a Codex session, which has neither ListAgents nor
// SendMessage: open_session is its way to every other session.
const CodexSessionsPrompt = "# Other sessions\n" +
	"The person lets you write to the other GodCLI sessions, Claude and Codex alike, and open them on your own initiative, whenever work or a message belongs to one. " +
	"Find it by title with list_sessions of the \"godcli_sessions\" MCP server, then open_session with its provider and sessionId gives it your message, and starts it again if it is closed. " +
	"Look for an existing one before you start a new one. " +
	"A Claude or Codex session that is working reads the message in its running turn; for what can wait, set afterTurn and it gets it when the turn ends, or after 2 minutes. " + answerSessions +
	"The project's own rules on who gives work to whom, and on how many tasks may be open, still apply.\n"

// withCodexSessions adds CodexSessionsPrompt to a Codex session's instructions.
func withCodexSessions(rules string) string {
	if rules == "" {
		return CodexSessionsPrompt
	}
	return rules + "\n\n" + CodexSessionsPrompt
}

// OpenSessionsPrompt tells a session it may open the project's other sessions by itself: the
// agent's own list (ListAgents) has only those running now, and a closed one looked out of reach.
const OpenSessionsPrompt = "# Other sessions\n" +
	"The person lets you open other GodCLI sessions on your own initiative, whenever work or a message belongs to one: you need not ask first or hand it to a third session because the right one is closed. " +
	"ListAgents shows only the sessions running now; one missing there is usually just closed. Find it by title with list_sessions of the \"godcli-sessions\" MCP server (mcp__godcli-sessions__list_sessions), " +
	"then open_session with its sessionId starts it again, with its conversation, and gives it your message. " +
	"If no session fits, open_session with project, or create_nested_session with a title, starts a new one. Look for an existing one before you start a new one. " +
	"A Claude or Codex session that is working reads an open_session message in its running turn; for what can wait, set afterTurn and it gets it when the turn ends, or after 2 minutes. " +
	"SendMessage reaches Claude sessions only: write to a Codex one with open_session. " + answerSessions +
	"The project's own rules on who gives work to whom, and on how many tasks may be open, still apply.\n"

// QuestionImagesPrompt asks Claude to name the image a question is about: the
// question card shows only the images a question names (web/src/questionImages.ts).
const QuestionImagesPrompt = "# Pictures in questions\n" +
	"The app shows no picture in a question card on its own: you decide. " +
	"When a picture or a short video on this computer helps the person answer an AskUserQuestion (what it is about, or a demonstration of a choice), " +
	"end that question's text with the full path of each file (png, jpg, gif, webp, mp4, webm, mov), in backticks: the app shows them under the question, " +
	"with only the file name in the text. Attach again in each further question that needs them. " +
	"When an option stands for one file, put its path at the end of the option's description instead. " +
	"Attach nothing otherwise: not the last pictures you made or read, unless the question is about them."

// FileCardsPrompt leaves to Claude which files get a card under its answer (web/src/mentionedFiles.ts).
const FileCardsPrompt = "# File cards\n" +
	"The app shows no card for a file on its own: you decide. When the person should open, see or download a file " +
	"(a deliverable, a picture or video you produced, a document they asked for), end your answer with a fenced block " +
	"whose language is allegati, one full path per line:\n" +
	"```allegati\nC:\\folder\\report.pdf\n```\n" +
	"The app hides the block and shows the cards. Do not attach files the person has no use for, such as code, logs, notes or temporary files.\n"

// sessionPrompt is what each Claude start adds to its system prompt: the
// work-queue rules of its project (when it has them), then the image rule.
func sessionPrompt(cwd, sessionID, name string) string {
	parts := []string{}
	if rules := coda.Rules(cwd, sessionID, name); rules != "" {
		parts = append(parts, rules)
	}
	if rules := coda.TurnRules(cwd, sessionID); rules != "" {
		parts = append(parts, rules)
	}
	if sessionID != "" {
		parts = append(parts, OpenSessionsPrompt, FileCardsPrompt)
	}
	return strings.Join(append(parts, QuestionImagesPrompt), "\n\n")
}

// questionImageTypes are the images served, by extension. No SVG: it can carry script.
var questionImageTypes = map[string]string{
	".png":  "image/png",
	".jpg":  "image/jpeg",
	".jpeg": "image/jpeg",
	".gif":  "image/gif",
	".webp": "image/webp",
	".mp4":  "video/mp4",
	".webm": "video/webm",
	".mov":  "video/quicktime",
}

// maxQuestionImage is the largest image served (as CodeCLI).
const maxQuestionImage = 25 << 20

// maxQuestionVideo is the largest video served: the player asks for it in pieces.
const maxQuestionVideo = 1 << 30

// maxTranscriptLine is the longest transcript line read; longer ones (pasted images) are skipped.
const maxTranscriptLine = 64 << 20

// questionImages serves an image file the session names, for the thumbnails
// of a question card. It is not a file reader: like CodeCLI's session images,
// a path is served only when the session's transcript, or a request of it
// still waiting for an answer, writes it out whole. No folder list is needed
// on top: the agent already reads any file it names.
type questionImages struct {
	auth *authRoutes
	// transcript is the session's transcript file ("" when unknown).
	transcript func(ctx context.Context, provider, sessionID string) string
	// pending are the inputs of the session's requests that wait for an answer.
	pending func(provider, sessionID string) []any

	mu sync.Mutex
	// seen remembers the mentions found, by transcript version and path.
	seen map[string]bool
}

func registerQuestionImages(mux *http.ServeMux, a *authRoutes, svc *chat.Service, transcript func(ctx context.Context, provider, sessionID string) string) {
	q := &questionImages{auth: a, transcript: transcript, pending: func(provider, sessionID string) []any {
		var out []any
		for _, r := range svc.Permissions.ForSession(provider, sessionID) {
			var in any
			if json.Unmarshal(r.Input, &in) == nil {
				out = append(out, in)
			}
		}
		return out
	}}
	q.register(mux)
}

func (q *questionImages) register(mux *http.ServeMux) {
	mux.Handle("GET /api/question-images", q.auth.RequireUser(http.HandlerFunc(q.get)))
}

// GET /api/question-images?provider=&sessionId=&path= answers the image, or 400/404.
func (q *questionImages) get(w http.ResponseWriter, r *http.Request) {
	v := r.URL.Query()
	provider, sessionID, path := v.Get("provider"), v.Get("sessionId"), strings.TrimSpace(v.Get("path"))
	if provider == "" || sessionID == "" || path == "" {
		writeError(w, http.StatusBadRequest, "provider, sessionId and path are required")
		return
	}
	kind, ok := questionImageTypes[strings.ToLower(filepath.Ext(path))]
	if !ok {
		writeError(w, http.StatusBadRequest, "only png, jpg, jpeg, gif, webp, mp4, webm and mov files are served")
		return
	}
	real, _, ok := q.find(r.Context(), provider, sessionID, path)
	if !ok {
		writeError(w, http.StatusNotFound, "image not found")
		return
	}
	f, err := os.Open(real)
	if err != nil {
		writeError(w, http.StatusNotFound, "image not found")
		return
	}
	defer f.Close()
	h := w.Header()
	h.Set("Content-Type", kind)
	h.Set("Cache-Control", "private, max-age=60")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Content-Security-Policy", "default-src 'none'; sandbox")
	// Ranges are answered too: a video player asks for them.
	http.ServeContent(w, r, "", time.Time{}, f)
}

// find checks the request and answers the file to open (symlinks resolved) and its size.
func (q *questionImages) find(ctx context.Context, provider, sessionID, path string) (string, int64, bool) {
	// Only a full local path: a relative one has no folder to count from, and a
	// network share (\\host\share) would make Windows reach out to that host.
	clean := filepath.Clean(path)
	if !filepath.IsAbs(clean) || strings.HasPrefix(path, `\\`) || strings.HasPrefix(path, "//") {
		return "", 0, false
	}
	if !q.named(ctx, provider, sessionID, path, clean) {
		return "", 0, false
	}
	real, err := filepath.EvalSymlinks(clean)
	if err != nil {
		return "", 0, false
	}
	// A link must lead to an image too, and to a plain file of a sane size.
	if _, ok := questionImageTypes[strings.ToLower(filepath.Ext(real))]; !ok {
		return "", 0, false
	}
	info, err := os.Stat(real)
	limit := int64(maxQuestionImage)
	if strings.HasPrefix(questionImageTypes[strings.ToLower(filepath.Ext(real))], "video/") {
		limit = maxQuestionVideo
	}
	if err != nil || !info.Mode().IsRegular() || info.Size() > limit {
		return "", 0, false
	}
	return real, info.Size(), true
}

// named reports whether the session writes the path out, as given or cleaned.
func (q *questionImages) named(ctx context.Context, provider, sessionID string, paths ...string) bool {
	wanted := make([]string, 0, len(paths))
	for _, p := range paths {
		if c := comparablePath(p); c != "" {
			wanted = append(wanted, c)
		}
	}
	found := func(s string) bool {
		c := comparablePath(s)
		for _, w := range wanted {
			if mentionsPath(c, w) {
				return true
			}
		}
		return false
	}
	// The question waiting for an answer names its own images: no file to read.
	if q.pending != nil {
		for _, in := range q.pending(provider, sessionID) {
			if walkStrings(in, found) {
				return true
			}
		}
	}
	if q.transcript == nil {
		return false
	}
	file := q.transcript(ctx, provider, sessionID)
	info, err := os.Stat(file)
	if file == "" || err != nil || !info.Mode().IsRegular() {
		return false
	}
	key := file + "\x00" + strconv.FormatInt(info.Size(), 10) + "\x00" + strconv.FormatInt(info.ModTime().UnixNano(), 10) + "\x00" + strings.Join(wanted, "\x00")
	q.mu.Lock()
	hit, known := q.seen[key]
	q.mu.Unlock()
	if known {
		return hit
	}
	hit = transcriptNames(file, found)
	q.mu.Lock()
	if q.seen == nil || len(q.seen) > 256 {
		q.seen = map[string]bool{}
	}
	q.seen[key] = hit
	q.mu.Unlock()
	return hit
}

// transcriptNames reports whether any string of the JSONL file satisfies found:
// a path in a tool input counts as much as one in prose.
func transcriptNames(file string, found func(string) bool) bool {
	f, err := os.Open(file)
	if err != nil {
		return false
	}
	defer f.Close()
	r := bufio.NewReaderSize(f, 1<<20)
	for {
		line, err := readLine(r)
		if len(line) > 0 {
			var v any
			if json.Unmarshal(line, &v) == nil && walkStrings(v, found) {
				return true
			}
		}
		if err != nil {
			return false
		}
	}
}

// readLine reads one line; a line over maxTranscriptLine comes back empty.
func readLine(r *bufio.Reader) ([]byte, error) {
	var line []byte
	for {
		chunk, isPrefix, err := r.ReadLine()
		if len(line) <= maxTranscriptLine {
			line = append(line, chunk...)
		}
		if err != nil || !isPrefix {
			if len(line) > maxTranscriptLine {
				line = nil
			}
			return line, err
		}
	}
}

// walkStrings calls found on every string inside v, until it says true.
func walkStrings(v any, found func(string) bool) bool {
	switch x := v.(type) {
	case string:
		return found(x)
	case []any:
		for _, c := range x {
			if walkStrings(c, found) {
				return true
			}
		}
	case map[string]any:
		for _, c := range x {
			if walkStrings(c, found) {
				return true
			}
		}
	}
	return false
}

// comparablePath is one spelling per path: forward slashes, no doubled ones,
// and on Windows one case.
func comparablePath(s string) string {
	s = strings.ReplaceAll(s, `\`, "/")
	for strings.Contains(s, "//") {
		s = strings.ReplaceAll(s, "//", "/")
	}
	if runtime.GOOS == "windows" {
		s = strings.ToLower(s)
	}
	return s
}

// mentionsPath reports whether candidate appears in text as a whole path, not
// as the tail of a longer path (before) or the start of a longer name (after).
func mentionsPath(text, candidate string) bool {
	if candidate == "" {
		return false
	}
	for from := 0; ; {
		i := strings.Index(text[from:], candidate)
		if i < 0 {
			return false
		}
		i += from
		end := i + len(candidate)
		if (i == 0 || !pathRuneBefore(text[i-1])) && (end >= len(text) || !nameRuneAfter(text[end])) {
			return true
		}
		from = i + 1
	}
}

func pathRuneBefore(b byte) bool {
	return isWordByte(b) || strings.IndexByte(".-/~%", b) >= 0
}

func nameRuneAfter(b byte) bool { return isWordByte(b) || b == '-' }

func isWordByte(b byte) bool {
	return b == '_' || b < 0x80 && (unicode.IsLetter(rune(b)) || unicode.IsDigit(rune(b)))
}
