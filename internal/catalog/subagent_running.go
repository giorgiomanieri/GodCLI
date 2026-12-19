package catalog

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"strings"
)

// An agent's transcript says when it ended: its last turn is an answer that
// stopped (end_turn), the user's interruption, or the user turn after its
// SubagentHandback. Anything else (a tool call waiting for its result, an
// answer still streaming, no turn yet) means it is still at work. A killed
// agent never writes that it ended: the client gives up on a silent one.

const runningTail = 256 << 10

type agentRow struct {
	Type    string `json:"type"`
	Message *struct {
		Content    json.RawMessage `json:"content"`
		StopReason string          `json:"stop_reason"`
	} `json:"message"`
}

type agentBlock struct {
	Type string `json:"type"`
	Name string `json:"name"`
	Text string `json:"text"`
}

func (r agentRow) blocks() []agentBlock {
	if r.Message == nil || len(r.Message.Content) == 0 || r.Message.Content[0] != '[' {
		return nil
	}
	var b []agentBlock
	_ = json.Unmarshal(r.Message.Content, &b)
	return b
}

func (r agentRow) text() string {
	if r.Message == nil || len(r.Message.Content) == 0 {
		return ""
	}
	if r.Message.Content[0] == '"' {
		var s string
		_ = json.Unmarshal(r.Message.Content, &s)
		return s
	}
	for _, b := range r.blocks() {
		if b.Type == "text" {
			return b.Text
		}
	}
	return ""
}

// agentRunning reads the end of an agent transcript and says whether it is still at work.
func agentRunning(path string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return false
	}
	start := max(info.Size()-runningTail, 0)
	if _, err := f.Seek(start, io.SeekStart); err != nil {
		return false
	}
	data, err := io.ReadAll(io.LimitReader(f, runningTail))
	if err != nil {
		return false
	}
	if start > 0 {
		// The first line was cut by the seek.
		if i := bytes.IndexByte(data, '\n'); i >= 0 {
			data = data[i+1:]
		}
	}
	return runningFromRows(data)
}

func runningFromRows(data []byte) bool {
	var last, reply *agentRow
	for _, line := range bytes.Split(data, []byte{'\n'}) {
		line = bytes.TrimSpace(line)
		if len(line) == 0 {
			continue
		}
		var r agentRow
		if json.Unmarshal(line, &r) != nil || r.Message == nil || (r.Type != "user" && r.Type != "assistant") {
			continue
		}
		row := r
		last = &row
		if r.Type == "assistant" {
			reply = &row
		}
	}
	if last == nil {
		return true
	}
	if last.Type == "user" {
		if strings.HasPrefix(last.text(), "[Request interrupted") {
			return false
		}
		if reply != nil {
			for _, b := range reply.blocks() {
				if b.Type == "tool_use" && b.Name == "SubagentHandback" {
					return false
				}
			}
		}
		return true
	}
	for _, b := range last.blocks() {
		if b.Type == "tool_use" {
			return true
		}
	}
	return last.Message.StopReason != "end_turn" && last.Message.StopReason != "stop_sequence"
}
