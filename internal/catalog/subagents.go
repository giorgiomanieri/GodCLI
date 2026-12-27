package catalog

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"

	"github.com/giorgiomanieri/godcli/internal/transcript"
)

// Claude Code writes the transcript of each agent a session spawns to
// <project>/<session>/subagents/agent-<id>.jsonl, next to agent-<id>.meta.json
// ({description, toolUseId, agentType, ...}). Its rows carry the parent's session id.

var (
	// ErrNotFound is returned for a session or subagent with no transcript.
	ErrNotFound = errors.New("not found")
	// ErrBadAgentID is returned for an agent id that could name another file.
	ErrBadAgentID = errors.New("invalid agent id")

	agentIDRE   = regexp.MustCompile(`^[A-Za-z0-9_-]{1,80}$`)
	agentFileRE = regexp.MustCompile(`^agent-([A-Za-z0-9_-]{1,80})\.jsonl$`)
)

// ValidAgentID reports whether id can only name a file inside a subagents folder.
func ValidAgentID(id string) bool { return agentIDRE.MatchString(id) }

// Subagent is one agent a Claude session spawned.
type Subagent struct {
	AgentID       string `json:"agentId"`
	Description   string `json:"description"`
	ToolUseID     string `json:"toolUseId"`
	Total         int    `json:"total"`
	LastTimestamp string `json:"lastTimestamp"`
	// Running: its transcript does not say it ended (see agentRunning).
	Running bool `json:"running"`
	// Steps are the states of the steps it means to take, when it keeps a plan (coda.AgentSteps).
	Steps []string `json:"steps,omitempty"`
	// Provider and SessionID name the session that does the work, when it is one of its own: a
	// Codex the Claude session started from its shell (see outsideAgents). AgentID is its id too.
	Provider  string `json:"provider,omitempty"`
	SessionID string `json:"sessionId,omitempty"`
}

type agentMeta struct {
	Description string `json:"description"`
	ToolUseID   string `json:"toolUseId"`
}

// subagentState holds what was read of the agent files, so a listing costs a stat per file.
type subagentState struct {
	mu        sync.Mutex              // guards summaries
	launchMu  sync.Mutex              // guards launches, outside and codex, held while a transcript is read
	summaries map[string]agentSummary // by transcript path
	launches  map[string]*launchScan  // by parent transcript path
	outside   map[string]*outsideScan // by parent transcript path
	codex     map[string]codexState   // by Codex transcript path
}

type agentSummary struct {
	size, mtime int64
	total       int
	last        string
	running     bool
	meta        agentMeta
}

const maxSummaries = 4000

type launch struct{ description, toolUseID string }

// launchScan is what was read of a parent transcript: the agents its tool results name.
type launchScan struct {
	offset, size, mtime int64
	byAgent             map[string]launch
}

func (c *Catalog) subState() *subagentState {
	c.subOnce.Do(func() {
		c.sub = &subagentState{summaries: map[string]agentSummary{}, launches: map[string]*launchScan{},
			outside: map[string]*outsideScan{}, codex: map[string]codexState{}}
	})
	return c.sub
}

// subagentsDir is the folder of a Claude session's agent transcripts.
func subagentsDir(sessionPath string) string {
	return filepath.Join(strings.TrimSuffix(sessionPath, filepath.Ext(sessionPath)), "subagents")
}

func (c *Catalog) claudeSessionPath(ctx context.Context, sessionID string) (string, error) {
	path := c.Path(ctx, string(transcript.ProviderClaude), sessionID)
	if path == "" {
		return "", ErrNotFound
	}
	return path, nil
}

// Subagents lists the agents a Claude session spawned, and the Codex sessions it started from its
// shell, most recently active first.
func (c *Catalog) Subagents(ctx context.Context, sessionID string) ([]Subagent, error) {
	path, err := c.claudeSessionPath(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	dir := subagentsDir(path)
	entries, _ := os.ReadDir(dir) // no folder: no agents of its own
	out := []Subagent{}
	st := c.subState()
	var needLaunch bool
	for _, e := range entries {
		m := agentFileRE.FindStringSubmatch(e.Name())
		if m == nil || e.IsDir() {
			continue
		}
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		sum, err := st.summary(filepath.Join(dir, e.Name()), sessionID)
		if err != nil {
			continue
		}
		s := Subagent{AgentID: m[1], Description: sum.meta.Description, ToolUseID: sum.meta.ToolUseID, Total: sum.total, LastTimestamp: sum.last, Running: sum.running}
		needLaunch = needLaunch || s.Description == "" || s.ToolUseID == ""
		out = append(out, s)
	}
	if needLaunch {
		launches := st.launchInfo(path)
		for i := range out {
			l := launches[out[i].AgentID]
			if out[i].Description == "" {
				out[i].Description = l.description
			}
			if out[i].ToolUseID == "" {
				out[i].ToolUseID = l.toolUseID
			}
		}
	}
	out = append(out, c.outsideAgents(ctx, path)...)
	sort.SliceStable(out, func(i, j int) bool { return out[i].LastTimestamp > out[j].LastTimestamp })
	return out, nil
}

// SubagentMessages returns a page of one agent's conversation; offset counts from the newest message.
func (c *Catalog) SubagentMessages(ctx context.Context, sessionID, agentID string, limit, offset int) (transcript.Page, error) {
	if !ValidAgentID(agentID) {
		return transcript.Page{}, ErrBadAgentID
	}
	path, err := c.claudeSessionPath(ctx, sessionID)
	if err != nil {
		return transcript.Page{}, err
	}
	file := filepath.Join(subagentsDir(path), "agent-"+agentID+".jsonl")
	if info, err := os.Stat(file); err != nil || !info.Mode().IsRegular() {
		return transcript.Page{}, ErrNotFound
	}
	idx, err := c.index(file, transcript.ProviderClaude, sessionID)
	if err != nil {
		return transcript.Page{}, err
	}
	if limit == 0 || limit > 500 {
		limit = 50
	}
	page, err := idx.ReadPage(limit, offset)
	if err == nil {
		c.fillAgentIDs(path, page.Messages)
	}
	return page, err
}

// fillAgentIDs links the Task/Agent calls whose result names no agent through the meta files,
// which record the spawning call's id (an agent still starting has no result yet).
func (c *Catalog) fillAgentIDs(sessionPath string, msgs []transcript.Message) {
	need := false
	for i := range msgs {
		m := &msgs[i]
		if m.Kind == transcript.KindToolUse && m.AgentID == "" && (m.ToolName == "Task" || m.ToolName == "Agent") {
			need = true
			break
		}
	}
	if !need {
		return
	}
	dir := subagentsDir(sessionPath)
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	st := c.subState()
	byTool := map[string]string{}
	for _, e := range entries {
		if m := agentFileRE.FindStringSubmatch(e.Name()); m != nil {
			if meta := st.meta(filepath.Join(dir, e.Name())); meta.ToolUseID != "" {
				byTool[meta.ToolUseID] = m[1]
			}
		}
	}
	for i := range msgs {
		m := &msgs[i]
		if m.Kind == transcript.KindToolUse && m.AgentID == "" {
			if id, ok := byTool[m.ToolID]; ok {
				m.AgentID = id
			}
		}
	}
}

// meta reads agent-<id>.meta.json next to an agent transcript, from the summary cache when it can.
func (s *subagentState) meta(agentPath string) agentMeta {
	s.mu.Lock()
	sum, ok := s.summaries[agentPath]
	s.mu.Unlock()
	if ok && sum.meta.ToolUseID != "" {
		return sum.meta
	}
	return readAgentMeta(agentPath)
}

func readAgentMeta(agentPath string) agentMeta {
	var m agentMeta
	f, err := os.Open(strings.TrimSuffix(agentPath, ".jsonl") + ".meta.json")
	if err != nil {
		return m
	}
	defer f.Close()
	_ = json.NewDecoder(io.LimitReader(f, 1<<20)).Decode(&m)
	return m
}

// summary returns the message count, last timestamp and meta of one agent transcript.
func (s *subagentState) summary(path, sessionID string) (agentSummary, error) {
	info, err := os.Stat(path)
	if err != nil {
		return agentSummary{}, err
	}
	size, mtime := info.Size(), info.ModTime().UnixNano()
	s.mu.Lock()
	cached, ok := s.summaries[path]
	s.mu.Unlock()
	if ok && cached.size == size && cached.mtime == mtime {
		return cached, nil
	}
	idx, err := transcript.BuildIndex(path, transcript.Options{Provider: transcript.ProviderClaude, SessionID: sessionID})
	if err != nil {
		return agentSummary{}, err
	}
	meta, _ := transcript.ReadMeta(path)
	sum := agentSummary{size: size, mtime: mtime, total: idx.Total(), last: meta.LastTimestamp, running: agentRunning(path), meta: readAgentMeta(path)}
	s.mu.Lock()
	if len(s.summaries) >= maxSummaries {
		for k := range s.summaries {
			delete(s.summaries, k)
			break
		}
	}
	s.summaries[path] = sum
	s.mu.Unlock()
	return sum, nil
}

// launchInfo reads (from where it stopped last time) the parent transcript's tool results that
// name an agent: the fallback for agents without a meta file.
func (s *subagentState) launchInfo(parent string) map[string]launch {
	s.launchMu.Lock()
	defer s.launchMu.Unlock()
	info, err := os.Stat(parent)
	if err != nil {
		return nil
	}
	ls := s.launches[parent]
	if ls != nil && ls.size == info.Size() && ls.mtime == info.ModTime().UnixNano() {
		return ls.byAgent
	}
	if ls == nil || info.Size() < ls.offset {
		ls = &launchScan{byAgent: map[string]launch{}}
	}
	if f, err := os.Open(parent); err == nil {
		ls.offset = scanLines(f, ls.offset, func(line []byte) {
			if bytes.Contains(line, agentIDKey) {
				noteLaunch(line, ls.byAgent)
			}
		})
		f.Close()
	}
	ls.size, ls.mtime = info.Size(), info.ModTime().UnixNano()
	if len(s.launches) >= 200 {
		for k := range s.launches {
			delete(s.launches, k)
			break
		}
	}
	s.launches[parent] = ls
	return ls.byAgent
}

var agentIDKey = []byte(`"agentId"`)

const maxLaunchLine = 16 << 20

// scanLines gives each complete line from offset to each (valid only during the call) and returns
// where the last complete line ends.
func scanLines(f *os.File, offset int64, each func(line []byte)) int64 {
	if _, err := f.Seek(offset, io.SeekStart); err != nil {
		return offset
	}
	rd := bufio.NewReaderSize(f, 256<<10)
	var buf []byte
	raw, tooLong := 0, false
	for {
		chunk, err := rd.ReadSlice('\n')
		raw += len(chunk)
		if !tooLong {
			if len(buf)+len(chunk) > maxLaunchLine {
				tooLong, buf = true, buf[:0]
			} else {
				buf = append(buf, chunk...)
			}
		}
		if errors.Is(err, bufio.ErrBufferFull) {
			continue
		}
		if err != nil {
			return offset // a half-written last line is read again next time
		}
		offset += int64(raw)
		if !tooLong {
			each(buf)
		}
		buf, raw, tooLong = buf[:0], 0, false
	}
}

func noteLaunch(line []byte, into map[string]launch) {
	var row struct {
		ToolUseResult json.RawMessage `json:"toolUseResult"`
		Message       *struct {
			Content json.RawMessage `json:"content"`
		} `json:"message"`
	}
	if json.Unmarshal(line, &row) != nil || len(row.ToolUseResult) == 0 || row.ToolUseResult[0] != '{' {
		return
	}
	var r struct {
		AgentID     string `json:"agentId"`
		Description string `json:"description"`
	}
	if json.Unmarshal(row.ToolUseResult, &r) != nil || !ValidAgentID(r.AgentID) {
		return
	}
	l := launch{description: r.Description}
	if row.Message != nil {
		var parts []struct {
			Type      string `json:"type"`
			ToolUseID string `json:"tool_use_id"`
		}
		if json.Unmarshal(row.Message.Content, &parts) == nil {
			for _, p := range parts {
				if p.Type == "tool_result" && p.ToolUseID != "" {
					l.toolUseID = p.ToolUseID
					break
				}
			}
		}
	}
	into[r.AgentID] = l
}
