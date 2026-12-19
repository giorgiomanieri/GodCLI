package transcript

import (
	"bytes"
	"io"
	"os"
	"strings"
)

const maxResponseSpan = 64 // rows looked at when completing an API response split over a page edge

// ReadPage returns one page of the conversation, oldest message first. offset counts messages from
// the newest end (0 is the latest page) and limit is the page size; a negative limit returns
// everything older than offset. Only the lines of the page are parsed, plus the lines holding the
// results of the page's tool calls. The total comes from the index.
func (ix *Index) ReadPage(limit, offset int) (Page, error) {
	ix.mu.Lock()
	defer ix.mu.Unlock()
	ix.finalize()
	page, err := ix.readPage(limit, offset)
	if err == nil {
		ix.fillContext(&page)
	}
	return page, err
}

// readPage cuts the page; callers hold ix.mu and have finalized the index.
func (ix *Index) readPage(limit, offset int) (Page, error) {
	if offset < 0 {
		offset = 0
	}
	page := Page{Messages: []Message{}, Total: ix.total, Offset: offset, Limit: limit}
	end := max(0, ix.total-offset)
	start := 0
	if limit >= 0 {
		start = max(0, end-limit)
	}
	page.HasMore = start > 0
	if end <= start {
		return page, nil
	}

	// Walk back from the newest row to the rows covering [start, end).
	pos := ix.total
	first, last, firstStart := -1, -1, 0
	for i := len(ix.rows) - 1; i >= 0; i-- {
		r := &ix.rows[i]
		if r.msgs == 0 || ix.isDead(i) {
			continue
		}
		rowStart := pos - int(r.msgs)
		pos = rowStart
		if rowStart >= end {
			continue
		}
		if last < 0 {
			last = i
		}
		first, firstStart = i, rowStart
		if rowStart <= start {
			break
		}
	}
	if first < 0 {
		return page, nil
	}

	f, err := os.Open(ix.path)
	if err != nil {
		return page, err
	}
	defer f.Close()

	win := ix.windowRows(f, first, last)
	var all []Message
	skip := start - firstStart // messages of the first page row that are older than the page
	for _, ri := range win {
		msgs, err := ix.readRow(f, ri)
		if err != nil {
			return page, err
		}
		if ri == first {
			skip += len(all)
		}
		all = append(all, msgs...)
	}
	consolidateUsage(all)
	lo := min(max(skip, 0), len(all))
	hi := min(lo+(end-start), len(all))
	page.Messages = all[lo:hi:hi]
	ix.attachResults(f, page.Messages)
	return page, nil
}

// windowRows lists the live message rows from first to last, widened at both edges by the rows of
// an API response the page edge cuts through (Claude writes one row per block of a response).
func (ix *Index) windowRows(f *os.File, first, last int) []int {
	var win []int
	for i := first; i <= last; i++ {
		if ix.rows[i].msgs > 0 && !ix.isDead(i) {
			win = append(win, i)
		}
	}
	if ix.provider != ProviderClaude || len(win) == 0 {
		return win
	}
	if id := ix.responseID(f, first); id != "" {
		var before []int
		for i, n := first-1, 0; i >= 0 && n < maxResponseSpan; i-- {
			if ix.rows[i].msgs == 0 || ix.isDead(i) {
				continue
			}
			if ix.responseID(f, i) != id {
				break
			}
			before = append(before, i)
			n++
		}
		for k := len(before) - 1; k >= 0; k-- {
			win = append([]int{before[k]}, win...)
		}
	}
	if id := ix.responseID(f, last); id != "" {
		for i, n := last+1, 0; i < len(ix.rows) && n < maxResponseSpan; i++ {
			if ix.rows[i].msgs == 0 || ix.isDead(i) {
				continue
			}
			if ix.responseID(f, i) != id {
				break
			}
			win = append(win, i)
			n++
		}
	}
	return win
}

// responseID is the API response id of an assistant row, or "".
func (ix *Index) responseID(f *os.File, i int) string {
	if ix.rows[i].flags&fAssistant == 0 {
		return ""
	}
	line, err := ix.readLineAt(f, i)
	if err != nil {
		return ""
	}
	id := ""
	eachField(line, func(k, v []byte) bool {
		if string(k) != "message" {
			return true
		}
		eachField(v, func(k, v []byte) bool {
			if string(k) == "id" {
				s, _ := strInner(v)
				id = string(s)
				return false
			}
			return true
		})
		return false
	})
	return id
}

// readLineAt reads row i into a fresh slice.
func (ix *Index) readLineAt(f *os.File, i int) ([]byte, error) {
	r := ix.rows[i]
	b := make([]byte, r.n)
	if _, err := f.ReadAt(b, r.off); err != nil && !(err == io.EOF && len(b) > 0) {
		return nil, err
	}
	return bytes.TrimSpace(b), nil
}

// readRow normalizes row i and keeps the messages a page shows.
func (ix *Index) readRow(f *os.File, i int) ([]Message, error) {
	line, err := ix.readLineAt(f, i)
	if err != nil {
		return nil, err
	}
	var msgs []Message
	if IsMirrored(ix.provider) {
		msgs, err = normalizeMirrorLine(line, ix.sessionID, ix.provider)
	} else if ix.provider == ProviderCodex {
		msgs, err = normalizeCodexLine(line, ix.sessionID, ix.rows[i].off)
	} else {
		msgs, err = normalizeClaudeRow(line, ix.sessionID, ix.rows[i].off)
	}
	if err != nil {
		return nil, nil // a half-written or damaged row is skipped, as CodeCLI does
	}
	out := msgs[:0]
	for _, m := range msgs {
		if !(m.Kind == KindToolResult && m.ToolID != "") {
			out = append(out, m)
		}
	}
	return out, nil
}

// attachResults pairs the page's tool calls with their results.
func (ix *Index) attachResults(f *os.File, msgs []Message) {
	type fetched struct {
		claude map[string]claudeResult
	}
	cache := map[int32]*fetched{}
	for i := range msgs {
		m := &msgs[i]
		if m.Kind != KindToolUse || m.ToolID == "" || IsMirrored(ix.provider) {
			continue
		}
		if ix.provider == ProviderCodex {
			ix.attachCodexResult(f, m)
			continue
		}
		rows := ix.resultRows(hashStr(m.ToolID))
		// the newest live row wins, as the later row overwrites the earlier in CodeCLI
		for k := len(rows) - 1; k >= 0; k-- {
			ri := rows[k]
			if ix.isDead(int(ri)) {
				continue
			}
			fe := cache[ri]
			line, err := ix.readLineAt(f, int(ri))
			if err != nil {
				continue
			}
			if fe == nil {
				fe = &fetched{claude: claudeResultsIn(line)}
				cache[ri] = fe
			}
			if r, ok := fe.claude[m.ToolID]; ok {
				m.ToolResult = &ToolResult{
					Content:       truncateChars(r.content),
					IsError:       r.isError,
					ToolUseResult: truncateNested(r.toolUseResult),
					Timestamp:     r.timestamp,
				}
				m.AgentID = r.agentID
				break
			}
		}
	}
}

// attachCodexResult pairs one Codex tool call with its output. A file card of a patch (id
// "<call>#<n>") takes the outcome patch_apply_end reports for its call; without one it counts as
// applied, as in CodeCLI. Every other call takes its call's newest output.
func (ix *Index) attachCodexResult(f *os.File, m *Message) {
	if m.ToolResult != nil {
		return // closed when it was read (plans, web searches, suffixed exec rows)
	}
	base, patchRow := m.ToolID, false
	if i := strings.IndexByte(base, '#'); i > 0 {
		base, patchRow = base[:i], true
	}
	isPatch := patchRow || m.ToolName == "Edit" || m.ToolName == "Write" || m.ToolName == "ApplyPatch"
	var output, patch *codexResult
	rows := ix.resultRows(hashStr(base))
	for k := len(rows) - 1; k >= 0 && (output == nil || (isPatch && patch == nil)); k-- {
		line, err := ix.readLineAt(f, int(rows[k]))
		if err != nil {
			continue
		}
		r, ok := codexResultIn(line)
		if !ok || r.callID != base {
			continue
		}
		if r.patch {
			if patch == nil {
				patch = &r
			}
		} else if output == nil {
			output = &r
		}
	}
	switch {
	case isPatch && patch != nil:
		m.ToolResult = &ToolResult{Content: truncateChars(patch.output), IsError: patch.failed, Timestamp: patch.timestamp}
	case patchRow:
		m.ToolResult = &ToolResult{}
	case output != nil:
		res := &ToolResult{Content: output.output, Timestamp: output.timestamp}
		if m.ToolName == "Bash" {
			cleaned, code := cleanShellOutput(output.output)
			res.Content = cleaned
			res.IsError = code != nil && *code != 0
		}
		res.Content = truncateChars(res.Content)
		m.ToolResult = res
	}
}
