package transcript

import (
	"bufio"
	"bytes"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Forking writes a copy of a conversation, cut at one of its messages, as a new
// session its CLI can resume. It follows what CodeCLI gets from the Claude
// Agent SDK (forkSession: every uuid remapped, the parentUuid chain rewritten,
// the cut inclusive of the row named) and from Codex's thread/fork (a new
// rollout with its own thread id and a forked_from_id back-reference, cut at
// the end of a turn). The source file is only read.

var (
	// ErrAnchorNotFound means the message to cut at is not in the transcript.
	ErrAnchorNotFound = errors.New("the message is no longer in the conversation")
	// ErrNotFirstPrompt means a Codex prompt shares its turn with an earlier one:
	// the cut is per turn, so it would take the earlier prompt with it.
	ErrNotFirstPrompt = errors.New("only the first message of a Codex turn can be edited or forked")
	// ErrNoTurn means the Codex rollout records no turn for the message (an old CLI).
	ErrNoTurn = errors.New("this Codex conversation records no turns: it cannot be cut at a message")
)

// readRows reads a JSONL file as lines, each with its byte offset; blank lines are skipped.
func readRows(path string) ([][]byte, []int64, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, nil, err
	}
	var lines [][]byte
	var offs []int64
	var off int64
	for len(data) > 0 {
		i := bytes.IndexByte(data, '\n')
		line := data
		if i >= 0 {
			line = data[:i]
			data = data[i+1:]
		} else {
			data = nil
		}
		start := off
		off += int64(len(line)) + 1
		line = bytes.TrimRight(line, "\r")
		if len(bytes.TrimSpace(line)) == 0 {
			continue
		}
		lines = append(lines, line)
		offs = append(offs, start)
	}
	return lines, offs, nil
}

// writeNew writes rows to path as JSONL, through a temporary file, and refuses to replace a file.
func writeNew(path string, rows [][]byte) error {
	if _, err := os.Stat(path); err == nil {
		return fmt.Errorf("%s exists already", filepath.Base(path))
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".fork-*.tmp")
	if err != nil {
		return err
	}
	w := bufio.NewWriter(tmp)
	for _, r := range rows {
		_, _ = w.Write(r)
		_ = w.WriteByte('\n')
	}
	err = w.Flush()
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(tmp.Name(), path)
	}
	if err != nil {
		_ = os.Remove(tmp.Name())
	}
	return err
}

// cFork is what a fork reads of a Claude row.
type cFork struct {
	Type              string  `json:"type"`
	UUID              string  `json:"uuid"`
	ParentUUID        *string `json:"parentUuid"`
	LogicalParentUUID string  `json:"logicalParentUuid"`
	MessageID         string  `json:"messageId"`
}

// claudeDropped are rows without a uuid a fork leaves out: titles and summaries
// of the source, and queue and prompt bookkeeping that belongs to its own run.
var claudeDropped = map[string]bool{"summary": true, "custom-title": true, "ai-title": true, "last-prompt": true, "queue-operation": true, "tag": true}

// claudeIDFields hold row ids; a fork gives each id a new value.
var claudeIDFields = []string{"uuid", "parentUuid", "logicalParentUuid", "messageId", "leafUuid", "sourceToolAssistantUUID"}

// ClaudeFork writes to dst a copy of the Claude transcript src under the
// session id newID. With upTo set the copy is the conversation that leads to
// that row (its parentUuid chain, compactions followed), ending with it; with
// upTo empty it is the whole file (a duplicate).
func ClaudeFork(src, dst, newID, upTo string, move ...Move) error {
	lines, _, err := readRows(src)
	if err != nil {
		return err
	}
	rows := make([]cFork, len(lines))
	at := map[string]int{}
	for i, l := range lines {
		if json.Unmarshal(l, &rows[i]) == nil && rows[i].UUID != "" {
			at[rows[i].UUID] = i
		}
	}
	last := len(lines) - 1
	var chain map[string]bool
	if upTo != "" {
		end, ok := at[upTo]
		if !ok {
			return ErrAnchorNotFound
		}
		last = end
		chain = map[string]bool{}
		for id := upTo; id != "" && !chain[id]; {
			i, ok := at[id]
			if !ok {
				break
			}
			chain[id] = true
			r := rows[i]
			switch {
			case r.ParentUUID != nil && *r.ParentUUID != "":
				id = *r.ParentUUID
			default:
				// A compaction starts a new chain; the conversation before it goes on through logicalParentUuid.
				id = r.LogicalParentUUID
			}
		}
	}

	ids := map[string]string{}
	newIDOf := func(old string) string {
		if n, ok := ids[old]; ok {
			return n
		}
		n := NewUUID()
		ids[old] = n
		return n
	}
	var out [][]byte
	for i := 0; i <= last; i++ {
		r := rows[i]
		switch {
		case r.UUID != "":
			if chain != nil && !chain[r.UUID] {
				continue
			}
		case claudeDropped[r.Type]:
			continue
		case r.Type == "file-history-snapshot" && chain != nil && !chain[r.MessageID]:
			continue
		}
		var obj map[string]json.RawMessage
		if json.Unmarshal(lines[i], &obj) != nil {
			continue
		}
		if _, ok := obj["sessionId"]; ok {
			obj["sessionId"] = rawJSON(newID)
		}
		for _, f := range claudeIDFields {
			var v string
			if raw, ok := obj[f]; ok && json.Unmarshal(raw, &v) == nil && v != "" {
				if _, known := at[v]; known || f == "uuid" {
					obj[f] = rawJSON(newIDOf(v))
				}
			}
		}
		b, err := json.Marshal(obj)
		if err != nil {
			return err
		}
		out = append(out, b)
	}
	if len(out) == 0 {
		return ErrAnchorNotFound
	}
	return writeNew(dst, moveRows(out, move))
}

// ClaudeEditPoint is the row to resume through so that the user row anchor is
// replaced: its nearest assistant ancestor (the row right before it can be an
// attachment or an injected note). "" means nothing precedes the prompt and the
// conversation starts over.
func ClaudeEditPoint(src, anchor string) (string, error) {
	lines, _, err := readRows(src)
	if err != nil {
		return "", err
	}
	rows := map[string]cFork{}
	for _, l := range lines {
		var r cFork
		if json.Unmarshal(l, &r) == nil && r.UUID != "" {
			rows[r.UUID] = r
		}
	}
	target, ok := rows[anchor]
	if !ok {
		return "", ErrAnchorNotFound
	}
	seen := map[string]bool{anchor: true}
	parent := target.ParentUUID
	for parent != nil && *parent != "" && !seen[*parent] {
		seen[*parent] = true
		p, ok := rows[*parent]
		if !ok {
			break
		}
		if p.Type == "assistant" {
			return p.UUID, nil
		}
		parent = p.ParentUUID
	}
	return "", nil
}

// xFork is what a fork reads of a Codex rollout row.
type xFork struct {
	Type    string `json:"type"`
	Payload struct {
		Type     string          `json:"type"`
		TurnID   string          `json:"turn_id"`
		NumTurns json.Number     `json:"num_turns"`
		Kind     string          `json:"kind"`
		Message  json.RawMessage `json:"message"`
		Item     struct {
			Type string `json:"type"`
		} `json:"item"`
	} `json:"payload"`
}

// isPrompt reports a row the chat shows as a user message (see normalizeCodexLine).
func (r *xFork) isPrompt() bool {
	if r.Type != "event_msg" {
		return false
	}
	switch r.Payload.Type {
	case "user_message":
		msg, _ := contentIsString(r.Payload.Message)
		return (r.Payload.Kind == "" || r.Payload.Kind == "plain") && strings.TrimSpace(msg) != ""
	case "item_completed":
		return r.Payload.Item.Type == "UserMessage"
	}
	return false
}

// CodexMessageOffset reads the rollout offset out of a Codex message id ("codex-1234", "codex-1234_2").
func CodexMessageOffset(id string) (int64, bool) {
	rest, ok := strings.CutPrefix(id, "codex-")
	if !ok {
		return 0, false
	}
	if i := strings.IndexByte(rest, '_'); i >= 0 {
		rest = rest[:i]
	}
	n, err := strconv.ParseInt(rest, 10, 64)
	return n, err == nil && n >= 0
}

// CodexTurnOf finds the turn of the prompt that starts at byte offset of the
// rollout, and the live turn before it ("" when it is the first). Codex rows
// carry no id of their own: the turn id (task_started, turn_context,
// task_complete) is the only address a prompt has, and it is what a fork cuts
// at. Turns retired by thread_rolled_back are not part of the thread any more.
func CodexTurnOf(src string, offset int64) (turn, previous string, err error) {
	lines, offs, err := readRows(src)
	if err != nil {
		return "", "", err
	}
	var live []string
	seen, retired := map[string]bool{}, map[string]bool{}
	prompts := map[string]int{}
	current, found := "", false
	for i, l := range lines {
		var r xFork
		if json.Unmarshal(l, &r) != nil {
			continue
		}
		if r.Type == "event_msg" && r.Payload.Type == "thread_rolled_back" {
			n, _ := r.Payload.NumTurns.Int64()
			for ; n > 0 && len(live) > 0; n-- {
				retired[live[len(live)-1]] = true
				live = live[:len(live)-1]
			}
			current = ""
			continue
		}
		if id := r.Payload.TurnID; id != "" {
			current = id
			if !seen[id] {
				seen[id] = true
				live = append(live, id)
			}
		}
		if !r.isPrompt() {
			continue
		}
		if offs[i] == offset {
			if current == "" {
				return "", "", ErrNoTurn
			}
			if prompts[current] > 0 {
				return "", "", ErrNotFirstPrompt
			}
			turn, found = current, true
		}
		if current != "" {
			prompts[current]++
		}
	}
	if !found || retired[turn] {
		return "", "", ErrAnchorNotFound
	}
	for i, id := range live {
		if id == turn {
			if i > 0 {
				previous = live[i-1]
			}
			return turn, previous, nil
		}
	}
	return "", "", ErrAnchorNotFound
}

// CodexFork writes to dst a copy of the Codex rollout src as the thread newID,
// with forked_from_id naming the source. With through set the copy ends with
// that turn (inclusive, as thread/fork's lastTurnId): at its task_complete, or
// before the first row of a turn that started after it; with through empty it
// is the whole rollout.
func CodexFork(src, dst, newID, through string, move ...Move) error {
	lines, _, err := readRows(src)
	if err != nil {
		return err
	}
	var out [][]byte
	seen := map[string]bool{}
	inside, metaDone := false, false
	for _, l := range lines {
		var r xFork
		_ = json.Unmarshal(l, &r)
		if through != "" {
			id := r.Payload.TurnID
			if inside && id != "" && !seen[id] {
				break
			}
			if id != "" {
				seen[id] = true
				if id == through {
					inside = true
				}
			}
		}
		if r.Type == "session_meta" && !metaDone {
			metaDone = true
			var row map[string]json.RawMessage
			var payload map[string]json.RawMessage
			if json.Unmarshal(l, &row) != nil || json.Unmarshal(row["payload"], &payload) != nil {
				return errors.New("unreadable session_meta row")
			}
			var old string
			_ = json.Unmarshal(payload["id"], &old)
			payload["id"] = rawJSON(newID)
			if old != "" {
				payload["forked_from_id"] = rawJSON(old)
			}
			row["payload"] = rawJSON(payload)
			b, err := json.Marshal(row)
			if err != nil {
				return err
			}
			out = append(out, b)
			continue
		}
		out = append(out, l)
		if through != "" && r.Type == "event_msg" && r.Payload.TurnID == through && (r.Payload.Type == "task_complete" || r.Payload.Type == "turn_aborted") {
			break
		}
	}
	if !metaDone {
		return errors.New("the rollout has no session_meta row")
	}
	if through != "" && !inside {
		return ErrAnchorNotFound
	}
	return writeNew(dst, moveRows(out, move))
}

// rawJSON is v as a JSON value for a row being rewritten.
func rawJSON(v any) json.RawMessage { b, _ := json.Marshal(v); return b }

// NewUUID is a random (version 4) UUID, the form of a Claude session id.
func NewUUID() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:])
}

// NewUUIDv7 is a time-ordered (version 7) UUID, the form of a Codex thread id.
func NewUUIDv7(now time.Time) string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	ms := uint64(now.UnixMilli())
	for i := 0; i < 6; i++ {
		b[i] = byte(ms >> (40 - 8*i))
	}
	b[6] = b[6]&0x0f | 0x70
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:])
}

var codexDayDir = regexp.MustCompile(`^\d{4}$|^\d{2}$`)

// CodexSessionsRoot is the sessions folder a rollout lies in (<root>/YYYY/MM/DD/rollout-*.jsonl),
// or the rollout's own folder when it is not laid out that way.
func CodexSessionsRoot(rollout string) string {
	dir := filepath.Dir(rollout)
	d, m, y := filepath.Base(dir), filepath.Base(filepath.Dir(dir)), filepath.Base(filepath.Dir(filepath.Dir(dir)))
	if len(y) == 4 && codexDayDir.MatchString(y) && len(m) == 2 && codexDayDir.MatchString(m) && len(d) == 2 && codexDayDir.MatchString(d) {
		return filepath.Dir(filepath.Dir(filepath.Dir(dir)))
	}
	return dir
}
