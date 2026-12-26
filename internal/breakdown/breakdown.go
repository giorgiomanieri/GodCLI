// Package breakdown splits what a Claude session sent to the model by where it came from (files
// read, command outputs, searches, scripts, the agent's answers, the user's messages), from its
// transcript. Sizes are characters turned into approximate tokens (4 characters each); "reread"
// is how many times the model read each piece again in the turns after it, which is where long
// outputs cost the most.
package breakdown

import (
	"bufio"
	"encoding/json"
	"os"
	"sort"
	"strings"
)

// Source is one origin of what the model read.
type Source struct {
	ID     string `json:"id"`
	Items  int    `json:"items"`
	Tokens int    `json:"tokens"`
	Reread int64  `json:"reread"`
}

// Report is a session's breakdown.
type Report struct {
	Sources []Source `json:"sources"`
	Turns   int      `json:"turns"`
	// Real counts from the transcript (what the API billed): new input, cache writes and reads, output.
	Input       int64 `json:"input"`
	CacheWrite  int64 `json:"cacheWrite"`
	CacheRead   int64 `json:"cacheRead"`
	Output      int64 `json:"output"`
}

// Group names the source of a tool.
func Group(tool string) string {
	switch {
	case tool == "Read" || tool == "NotebookRead":
		return "read"
	case tool == "Bash" || tool == "PowerShell" || tool == "BashOutput":
		return "commands"
	case tool == "Grep" || tool == "Glob" || tool == "LS":
		return "search"
	case tool == "REPL" || tool == "Poll":
		return "scripts"
	case tool == "Edit" || tool == "Write" || tool == "MultiEdit" || tool == "NotebookEdit":
		return "edits"
	case tool == "Agent" || tool == "Task":
		return "agents"
	case tool == "WebFetch" || tool == "WebSearch":
		return "web"
	case strings.HasPrefix(tool, "mcp__"):
		return "mcp"
	}
	return "otherTools"
}

type piece struct {
	group string
	chars int
	turn  int
	// end is the turn after which the model no longer read it (a compaction), 0 = to the last turn.
	end int
	// once: read by the model only in its own turn (thinking).
	once bool
}

type part struct {
	Type      string          `json:"type"`
	Text      string          `json:"text"`
	ID        string          `json:"id"`
	Name      string          `json:"name"`
	Input     json.RawMessage `json:"input"`
	ToolUseID string          `json:"tool_use_id"`
	Content   json.RawMessage `json:"content"`
}

type row struct {
	Type    string `json:"type"`
	Subtype string `json:"subtype"`
	IsMeta  bool   `json:"isMeta"`
	// IsVirtual marks a call a script made by itself (Code Mode) and its result: the
	// model neither wrote nor read them, only the script's own output.
	IsVirtual bool `json:"isVirtual"`
	Message struct {
		ID      string          `json:"id"`
		Content json.RawMessage `json:"content"`
		Usage   *struct {
			In    int64 `json:"input_tokens"`
			CW    int64 `json:"cache_creation_input_tokens"`
			CR    int64 `json:"cache_read_input_tokens"`
			Out   int64 `json:"output_tokens"`
		} `json:"usage"`
	} `json:"message"`
}

// File reads a Claude transcript.
func File(path string) (Report, error) {
	f, err := os.Open(path)
	if err != nil {
		return Report{}, err
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 64<<20)
	toolOf := map[string]string{}
	seen := map[string]bool{}
	var pieces []piece
	var rep Report
	turn := 0
	for sc.Scan() {
		var r row
		if json.Unmarshal(sc.Bytes(), &r) != nil || r.IsVirtual {
			continue
		}
		parts := partsOf(r.Message.Content)
		switch r.Type {
		case "system":
			// After a compaction the model reads a summary, not what came before.
			if r.Subtype == "compact_boundary" {
				for i := range pieces {
					if pieces[i].end == 0 {
						pieces[i].end = turn
					}
				}
			}
		case "assistant":
			if id := r.Message.ID; id != "" && !seen[id] {
				seen[id] = true
				turn++
				if u := r.Message.Usage; u != nil {
					rep.Input += u.In
					rep.CacheWrite += u.CW
					rep.CacheRead += u.CR
					rep.Output += u.Out
				}
			}
			for _, p := range parts {
				switch p.Type {
				case "text":
					pieces = append(pieces, piece{group: "answers", chars: len(p.Text), turn: turn})
				case "thinking":
					pieces = append(pieces, piece{group: "answers", chars: len(p.Text), turn: turn, once: true})
				case "tool_use":
					toolOf[p.ID] = p.Name
					pieces = append(pieces, piece{group: "answers", chars: len(p.Input), turn: turn})
				}
			}
		case "user":
			for _, p := range parts {
				switch p.Type {
				case "text":
					g := "messages"
					if r.IsMeta {
						g = "context"
					}
					pieces = append(pieces, piece{group: g, chars: len(p.Text), turn: turn})
				case "tool_result":
					pieces = append(pieces, piece{group: Group(toolOf[p.ToolUseID]), chars: resultChars(p.Content), turn: turn})
				}
			}
		}
	}
	rep.Turns = turn
	by := map[string]*Source{}
	for _, p := range pieces {
		s := by[p.group]
		if s == nil {
			s = &Source{ID: p.group}
			by[p.group] = s
		}
		t := (p.chars + 3) / 4
		s.Items++
		s.Tokens += t
		last := turn
		if p.end > 0 {
			last = p.end
		}
		if later := last - p.turn; later > 0 && !p.once {
			s.Reread += int64(t) * int64(later)
		}
	}
	for _, s := range by {
		rep.Sources = append(rep.Sources, *s)
	}
	sort.Slice(rep.Sources, func(i, j int) bool { return rep.Sources[i].Reread+int64(rep.Sources[i].Tokens) > rep.Sources[j].Reread+int64(rep.Sources[j].Tokens) })
	return rep, sc.Err()
}

func partsOf(raw json.RawMessage) []part {
	if len(raw) == 0 {
		return nil
	}
	if raw[0] == '"' {
		var s string
		_ = json.Unmarshal(raw, &s)
		return []part{{Type: "text", Text: s}}
	}
	var ps []part
	_ = json.Unmarshal(raw, &ps)
	return ps
}

func resultChars(raw json.RawMessage) int {
	n := 0
	for _, p := range partsOf(raw) {
		if p.Type == "text" {
			n += len(p.Text)
		} else {
			n += 1500 // an image or another block: a rough size
		}
	}
	return n
}
