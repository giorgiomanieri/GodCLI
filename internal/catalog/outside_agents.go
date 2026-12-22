package catalog

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path"
	"regexp"
	"strings"
	"time"

	"github.com/giorgiomanieri/godcli/internal/transcript"
)

// A Claude session can hand work to Codex by itself, with "codex exec" in a shell. Nothing tells
// GodCLI: the only trace is the command in the session's transcript, and the Codex session it
// started. The two are put together here, by the id after "resume", or for a new session by its
// folder and the time it began.

// outsideLaunch is one "codex exec" of a parent transcript.
type outsideLaunch struct {
	toolUseID, resume, dir, description string
	// The Codex session began between from and to: a call is written before it runs, or (from
	// Code Mode) once it has ended or gone to the background.
	at, from, to time.Time
	sessionID    string
	gaveUp       bool
}

type outsideScan struct {
	offset, size, mtime int64
	launches            []*outsideLaunch
}

// codexState is what was read of a Codex transcript: whether its last turn has ended.
type codexState struct {
	offset, size, mtime int64
	running             bool
	last                string
}

const (
	launchSlack = 30 * time.Second
	// giveUpAfter: a launch whose session is not in the catalog by then never began one.
	giveUpAfter = 10 * time.Minute
)

var (
	codexExecRE = regexp.MustCompile(`(?m)(?:^|[;&|(])[ \t]*(?:\w+=\S*[ \t]+)*["']?(?:[^\s"';|&]*[/\\])?codex(?:\.cmd|\.exe|\.ps1|\.js)?["']?[ \t]+(?:-\S+[ \t]+[^\s-]\S*[ \t]+)*exec\b`)
	codexDirRE  = regexp.MustCompile(`\s(?:-C|--cd)[ =]+("[^"]+"|'[^']+'|[^\s"']+)`)
	codexModel  = regexp.MustCompile(`\s(?:-m|--model)[ =]+["']?([\w.\-]+)`)
	codexResume = regexp.MustCompile(`\sresume\b[^\n;|&]*?([0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12})`)
	codexStdin  = regexp.MustCompile(`<[ \t]*("[^"]+"|'[^']+'|[^\s"'<]+)`)
	msysDrive   = regexp.MustCompile(`^/([a-zA-Z])(/|$)`)
	driveRE     = regexp.MustCompile(`^[a-zA-Z]:`)
)

func unquote(s string) string { return strings.Trim(s, "\"'") }

// sameDirKey writes a folder one way, whichever shell named it.
func sameDirKey(dir string) string {
	d := strings.ReplaceAll(dir, "\\", "/")
	if m := msysDrive.FindStringSubmatch(d); m != nil {
		d = m[1] + ":/" + d[len(m[0]):]
	}
	return strings.ToLower(strings.TrimSuffix(path.Clean(d), "/"))
}

// codexLaunches reads the "codex exec" commands of one shell call.
func codexLaunches(command, description, cwd string) []outsideLaunch {
	at := codexExecRE.FindAllStringIndex(command, -1)
	var out []outsideLaunch
	for i, m := range at {
		end := len(command)
		if i+1 < len(at) {
			end = at[i+1][0]
		}
		args := command[m[0]:end]
		l := outsideLaunch{dir: cwd}
		if d := codexDirRE.FindStringSubmatch(args); d != nil {
			dir := unquote(d[1])
			if strings.HasPrefix(dir, "/") || strings.HasPrefix(dir, "\\") || driveRE.MatchString(dir) {
				l.dir = dir
			} else {
				l.dir = cwd + "/" + dir
			}
		}
		if r := codexResume.FindStringSubmatch(args); r != nil {
			l.resume = r[1]
		}
		name := "Codex"
		if x := codexModel.FindStringSubmatch(args); x != nil {
			name = x[1]
		}
		what := strings.TrimSpace(description)
		if in := codexStdin.FindStringSubmatch(args); what == "" && in != nil {
			base := path.Base(strings.ReplaceAll(unquote(in[1]), "\\", "/"))
			what = strings.TrimSuffix(base, path.Ext(base))
		}
		l.description = name
		if what != "" {
			l.description += " · " + what
		}
		out = append(out, l)
	}
	return out
}

func noteCodexLaunch(line []byte, into *[]*outsideLaunch) {
	if !bytes.Contains(line, []byte("codex")) || !bytes.Contains(line, []byte(`"tool_use"`)) {
		return
	}
	var row struct {
		Type      string `json:"type"`
		Timestamp string `json:"timestamp"`
		Cwd       string `json:"cwd"`
		Message   *struct {
			Content json.RawMessage `json:"content"`
		} `json:"message"`
	}
	if json.Unmarshal(line, &row) != nil || row.Type != "assistant" || row.Message == nil {
		return
	}
	at, err := time.Parse(time.RFC3339, row.Timestamp)
	if err != nil {
		return
	}
	var parts []struct {
		Type  string          `json:"type"`
		ID    string          `json:"id"`
		Name  string          `json:"name"`
		Input json.RawMessage `json:"input"`
	}
	if json.Unmarshal(row.Message.Content, &parts) != nil {
		return
	}
	for _, p := range parts {
		if p.Type != "tool_use" || (p.Name != "Bash" && p.Name != "PowerShell") {
			continue
		}
		var in struct {
			Command     string  `json:"command"`
			Description string  `json:"description"`
			Timeout     float64 `json:"timeout"`
		}
		if json.Unmarshal(p.Input, &in) != nil {
			continue
		}
		wait := 2 * time.Minute
		if in.Timeout > 0 && in.Timeout <= 7_200_000 {
			wait = time.Duration(in.Timeout) * time.Millisecond
		}
		for _, l := range codexLaunches(in.Command, in.Description, row.Cwd) {
			l.toolUseID, l.at, l.from, l.to = p.ID, at, at.Add(-wait-launchSlack), at.Add(launchSlack)
			*into = append(*into, &l)
		}
	}
}

// outsideAgents lists the Codex sessions a Claude session started or went on with by "codex exec",
// once each, as the last launch describes them.
func (c *Catalog) outsideAgents(ctx context.Context, parent string) []Subagent {
	st := c.subState()
	st.launchMu.Lock()
	defer st.launchMu.Unlock()
	info, err := os.Stat(parent)
	if err != nil {
		return nil
	}
	sc := st.outside[parent]
	if sc == nil || info.Size() < sc.offset {
		sc = &outsideScan{}
		if len(st.outside) >= 200 {
			for k := range st.outside {
				delete(st.outside, k)
				break
			}
		}
		st.outside[parent] = sc
	}
	if sc.size != info.Size() || sc.mtime != info.ModTime().UnixNano() {
		f, err := os.Open(parent)
		if err != nil {
			return nil
		}
		sc.offset = scanLines(f, sc.offset, func(line []byte) { noteCodexLaunch(line, &sc.launches) })
		f.Close()
		sc.size, sc.mtime = info.Size(), info.ModTime().UnixNano()
	}
	taken := map[string]bool{}
	for _, l := range sc.launches {
		if l.sessionID != "" {
			taken[l.sessionID] = true
		}
	}
	byID := map[string]int{}
	var out []Subagent
	for _, l := range sc.launches {
		if l.sessionID == "" && !l.gaveUp {
			l.sessionID = c.launchedCodex(ctx, l, taken)
			taken[l.sessionID] = l.sessionID != ""
			l.gaveUp = l.sessionID == "" && ctx.Err() == nil && time.Since(l.at) > giveUpAfter
		}
		if l.sessionID == "" {
			continue
		}
		file := c.Path(ctx, string(transcript.ProviderCodex), l.sessionID)
		if file == "" {
			continue
		}
		s := st.codexState(file)
		a := Subagent{AgentID: l.sessionID, Description: l.description, ToolUseID: l.toolUseID, LastTimestamp: s.last,
			Running: s.running, Provider: string(transcript.ProviderCodex), SessionID: l.sessionID}
		if i, ok := byID[l.sessionID]; ok {
			out[i] = a
			continue
		}
		byID[l.sessionID] = len(out)
		out = append(out, a)
	}
	return out
}

// launchedCodex is the Codex session of a launch, "" while the catalog has none.
func (c *Catalog) launchedCodex(ctx context.Context, l *outsideLaunch, taken map[string]bool) string {
	if l.resume != "" {
		if c.Path(ctx, string(transcript.ProviderCodex), l.resume) != "" {
			return l.resume
		}
		return ""
	}
	const stamp = "2006-01-02T15:04:05.000Z"
	rows, err := c.db.QueryContext(ctx, `SELECT session_id, path, cwd, first_ts FROM transcripts
		WHERE provider = 'codex' AND subagent = 0 AND first_ts >= ? AND first_ts <= ?`, l.from.UTC().Format(stamp), l.to.UTC().Format(stamp))
	if err != nil {
		return ""
	}
	type candidate struct {
		id, file string
		away     time.Duration
	}
	var list []candidate
	for rows.Next() {
		var id, file, cwd, first string
		if rows.Scan(&id, &file, &cwd, &first) != nil || taken[id] || sameDirKey(cwd) != sameDirKey(l.dir) {
			continue
		}
		at, err := time.Parse(time.RFC3339, first)
		if err != nil {
			continue
		}
		list = append(list, candidate{id, file, at.Sub(l.at).Abs()})
	}
	rows.Close()
	best := -1
	for i, x := range list {
		if (best < 0 || x.away < list[best].away) && startedByExec(x.file) {
			best = i
		}
	}
	if best < 0 {
		return ""
	}
	return list[best].id
}

// startedByExec reports whether a Codex transcript says "codex exec" began it, not a person.
func startedByExec(file string) bool {
	f, err := os.Open(file)
	if err != nil {
		return false
	}
	defer f.Close()
	head := make([]byte, 4<<10)
	n, _ := f.Read(head)
	return bytes.Contains(head[:n], []byte(`"codex_exec"`))
}

// quietCodex is how long a Codex in a turn may write nothing before it counts as interrupted.
const quietCodex = 30 * time.Minute

// CodexWorking reports whether a Codex session is in a turn; ok is false when it has no transcript.
func (c *Catalog) CodexWorking(ctx context.Context, id string) (working, ok bool) {
	file := c.Path(ctx, string(transcript.ProviderCodex), id)
	if file == "" {
		return false, false
	}
	st := c.subState()
	st.launchMu.Lock()
	s := st.codexState(file)
	st.launchMu.Unlock()
	at, err := time.Parse(time.RFC3339, s.last)
	if err != nil {
		return false, false
	}
	return s.running && time.Since(at) < quietCodex, true
}

// codexState reads, from where it stopped last time, whether a Codex session is in a turn.
func (s *subagentState) codexState(file string) codexState {
	info, err := os.Stat(file)
	if err != nil {
		return codexState{}
	}
	st := s.codex[file]
	if st.size == info.Size() && st.mtime == info.ModTime().UnixNano() {
		return st
	}
	if info.Size() < st.offset {
		st = codexState{}
	}
	f, err := os.Open(file)
	if err != nil {
		return st
	}
	defer f.Close()
	st.offset = scanLines(f, st.offset, func(line []byte) {
		var row struct {
			Timestamp string `json:"timestamp"`
			Type      string `json:"type"`
			Payload   struct {
				Type string `json:"type"`
			} `json:"payload"`
		}
		turn := bytes.Contains(line, []byte(`"task_started"`)) || bytes.Contains(line, []byte(`"task_complete"`)) || bytes.Contains(line, []byte(`"turn_aborted"`))
		if !turn {
			// Only the time, which comes first: most rows are long.
			if m := rowTimeRE.FindSubmatch(line[:min(len(line), 200)]); m != nil {
				st.last = string(m[1])
			}
			return
		}
		if json.Unmarshal(line, &row) != nil {
			return
		}
		if row.Timestamp != "" {
			st.last = row.Timestamp
		}
		if row.Type == "event_msg" {
			switch row.Payload.Type {
			case "task_started":
				st.running = true
			case "task_complete", "turn_aborted":
				st.running = false
			}
		}
	})
	st.size, st.mtime = info.Size(), info.ModTime().UnixNano()
	if len(s.codex) >= maxSummaries {
		for k := range s.codex {
			delete(s.codex, k)
			break
		}
	}
	s.codex[file] = st
	return st
}

var rowTimeRE = regexp.MustCompile(`"timestamp":\s*"([^"]+)"`)
