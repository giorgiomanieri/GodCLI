// Package coda reads the work queue the agents keep in each project
// (<project>/.godcli/coda/*.json, the format CodeCLI also uses) and writes
// the rules that tell a Claude session how to keep its part of it.
package coda

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/giorgiomanieri/godcli/internal/safepath"
)

const (
	maxText  = 300
	maxTasks = 50
	maxFile  = 256 << 10
	// ProjectFile is the coordinator's file; it is not a session.
	ProjectFile = "progetto.json"
	// UserSource names the project file's "utente" list among the hidden items.
	UserSource = "utente"
)

// The task states a session may write.
const (
	Running = "inCorso"
	Queued  = "inCoda"
	Paused  = "inPausa"
)

var states = map[string]bool{Running: true, Queued: true, Paused: true}

// stemRe is what a session file may be called (its session id).
var stemRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$`)

// ValidStem reports whether s can name a session file.
func ValidStem(s string) bool { return stemRe.MatchString(s) && !strings.Contains(s, "..") }

// Folder is GodCLI's folder in a project; OldFolder is where the queue and the turn plans
// were kept before (the folder of CodeCLI, which GodCLI comes from): what sessions still
// write there is moved into Folder (Adopt).
const (
	Folder    = ".godcli"
	OldFolder = ".codecli"
)

// Dir is a project's queue folder.
func Dir(project string) string { return filepath.Join(project, Folder, "coda") }

// Task is one item of a session's queue.
type Task struct {
	ID    string `json:"id"`
	Text  string `json:"text"`
	State string `json:"state"`
}

// Entry is what one session file says.
type Entry struct {
	// SessionID is the file name without .json.
	SessionID string   `json:"sessionId"`
	Name      string   `json:"name"`
	UpdatedAt string   `json:"updatedAt"`
	Tasks     []Task   `json:"tasks"`
	Waiting   []string `json:"waiting"`
	// Error is set when the file could not be read (being written, not JSON).
	Error string `json:"error,omitempty"`
	// Modified is when the file was last written (Unix ms), to tell an old file from its successor's.
	Modified int64 `json:"-"`
}

// Snapshot is a project's queue.
type Snapshot struct {
	Entries []Entry `json:"entries"`
	// User is the coordinator's list of what waits for the person.
	User []string `json:"user"`
	// Later is the coordinator's plan for tomorrow, by session name.
	Later     map[string][]string `json:"later"`
	UpdatedAt string              `json:"updatedAt"`
}

func text(v any) string {
	s, _ := v.(string)
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > maxText {
		s = string(r[:maxText])
	}
	return s
}

func texts(v any) []string {
	list, _ := v.([]any)
	out := []string{}
	for _, item := range list {
		if s := text(item); s != "" {
			out = append(out, s)
			if len(out) >= maxTasks {
				break
			}
		}
	}
	return out
}

func tasks(v any) []Task {
	list, _ := v.([]any)
	out := []Task{}
	for _, item := range list {
		row, _ := item.(map[string]any)
		id, state := text(row["id"]), text(row["stato"])
		if id == "" || !states[state] {
			continue
		}
		out = append(out, Task{ID: id, Text: text(row["testo"]), State: state})
		if len(out) >= maxTasks {
			break
		}
	}
	return out
}

// inside reports whether the real path p is the real project folder or inside it.
func inside(realProject, p string) bool {
	rel, err := filepath.Rel(realProject, p)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel)
}

func validProject(project string) bool {
	return filepath.IsAbs(project) && !strings.HasPrefix(project, `\\`) && !strings.HasPrefix(project, "//")
}

// safeDir returns the project's queue folder when it is a real folder inside
// the project (no link or junction leading elsewhere); "" when there is none.
func safeDir(project string) (string, error) { return safeSub(project, Dir(project)) }

// safeSub is safeDir for any folder of the project's .godcli.
func safeSub(project, dir string) (string, error) {
	if !validProject(project) {
		return "", errors.New("invalid project path")
	}
	info, err := os.Lstat(dir)
	if err != nil {
		return "", nil
	}
	if !info.IsDir() {
		return "", nil
	}
	realProject, err1 := safepath.Real(project)
	realDir, err2 := safepath.Real(dir)
	if err1 != nil || err2 != nil {
		return "", nil
	}
	if !inside(realProject, realDir) {
		return "", errors.New("the queue folder leads outside the project")
	}
	return dir, nil
}

var dirLocks sync.Map // lower-case queue folder -> *sync.Mutex

// lockDir serialises GodCLI's changes to one queue folder.
func lockDir(dir string) func() {
	m, _ := dirLocks.LoadOrStore(strings.ToLower(filepath.Clean(dir)), &sync.Mutex{})
	mu := m.(*sync.Mutex)
	mu.Lock()
	return mu.Unlock
}

// plainUTF8 is data as UTF-8 without a byte order mark. Codex writes its files from Windows
// PowerShell, which puts one in front of UTF-8, or writes UTF-16 or the Windows code page.
func plainUTF8(data []byte) []byte {
	var order binary.ByteOrder
	switch {
	case bytes.HasPrefix(data, []byte{0xEF, 0xBB, 0xBF}):
		return data[3:]
	case bytes.HasPrefix(data, []byte{0xFF, 0xFE}):
		order = binary.LittleEndian
	case bytes.HasPrefix(data, []byte{0xFE, 0xFF}):
		order = binary.BigEndian
	case utf8.Valid(data):
		return data
	default:
		// The code page: its accented letters have the numbers they have in Unicode.
		out := make([]rune, len(data))
		for i, b := range data {
			out[i] = rune(b)
		}
		return []byte(string(out))
	}
	units := make([]uint16, 0, len(data)/2)
	for i := 2; i+1 < len(data); i += 2 {
		units = append(units, order.Uint16(data[i:]))
	}
	return []byte(string(utf16.Decode(units)))
}

// readJSON reads a small regular file (not a link) as JSON.
func readJSON(path string) (map[string]any, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, errors.New("not a regular file")
	}
	if info.Size() > maxFile {
		return nil, errors.New("file too large")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var v map[string]any
	if err := json.Unmarshal(plainUTF8(data), &v); err != nil {
		return nil, errors.New("not valid JSON")
	}
	return v, nil
}

func hiddenPath(dir string) string { return filepath.Join(dir, "nascoste", "voci.json") }

func readHidden(dir string) map[string][]string {
	raw, err := readJSON(hiddenPath(dir))
	out := map[string][]string{}
	if err != nil {
		return out
	}
	for k, v := range raw {
		if l := texts(v); len(l) > 0 {
			out[k] = l
		}
	}
	return out
}

func writeHidden(dir string, hidden map[string][]string) error {
	path := hiddenPath(dir)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	data, _ := json.MarshalIndent(hidden, "", "  ")
	tmp, err := os.CreateTemp(filepath.Dir(path), ".voci-*.tmp")
	if err != nil {
		return err
	}
	name := tmp.Name()
	_, werr := tmp.Write(data)
	if cerr := tmp.Close(); werr == nil {
		werr = cerr
	}
	if werr == nil {
		werr = os.Rename(name, path)
	}
	if werr != nil {
		os.Remove(name)
	}
	return werr
}

// Read returns a project's queue; nil when it has none. It never writes:
// hidden items their source dropped are forgotten by the next Hide.
func Read(project string) (*Snapshot, error) {
	Adopt(project)
	dir, err := safeDir(project)
	if err != nil || dir == "" {
		return nil, err
	}
	snap, _ := read(dir, readHidden(dir))
	if snap == nil || len(snap.Entries) == 0 && len(snap.User) == 0 && len(snap.Later) == 0 {
		return nil, nil
	}
	return snap, nil
}

// read is the queue in dir with the hidden items left out, and the hidden
// items their sources still list.
func read(dir string, hidden map[string][]string) (*Snapshot, map[string][]string) {
	names, err := os.ReadDir(dir)
	if err != nil {
		return nil, hidden
	}
	still := map[string][]string{}
	visible := func(source string, items []string) []string {
		h := map[string]bool{}
		for _, s := range hidden[source] {
			h[s] = true
		}
		out := []string{}
		for _, s := range items {
			if h[s] {
				still[source] = append(still[source], s)
			} else {
				out = append(out, s)
			}
		}
		return out
	}
	snap := &Snapshot{Entries: []Entry{}, User: []string{}, Later: map[string][]string{}}
	for _, de := range names {
		name := de.Name()
		if de.IsDir() || !strings.HasSuffix(name, ".json") || name == ProjectFile {
			continue
		}
		stem := strings.TrimSuffix(name, ".json")
		if !ValidStem(stem) {
			continue
		}
		e := Entry{SessionID: stem, Tasks: []Task{}, Waiting: []string{}}
		if info, err := de.Info(); err == nil {
			e.Modified = info.ModTime().UnixMilli()
		}
		raw, err := readJSON(filepath.Join(dir, name))
		if err != nil {
			e.Error = err.Error()
			if h := hidden[stem]; h != nil {
				still[stem] = h
			}
		} else {
			e.Name, e.UpdatedAt = text(raw["nome"]), text(raw["aggiornata"])
			e.Tasks = tasks(raw["compiti"])
			e.Waiting = visible(stem, texts(raw["attesa"]))
		}
		snap.Entries = append(snap.Entries, e)
		if len(snap.Entries) >= 100 {
			break
		}
	}
	sort.Slice(snap.Entries, func(i, j int) bool { return snap.Entries[i].SessionID < snap.Entries[j].SessionID })
	if raw, err := readJSON(filepath.Join(dir, ProjectFile)); err == nil {
		snap.UpdatedAt = text(raw["aggiornata"])
		snap.User = visible(UserSource, texts(raw["utente"]))
		if later, ok := raw["domani"].(map[string]any); ok {
			for k, v := range later {
				if l := texts(v); len(l) > 0 && text(k) != "" {
					snap.Later[text(k)] = l
				}
			}
		}
	} else if h := hidden[UserSource]; h != nil {
		still[UserSource] = h
	}
	return snap, still
}

// Unify keeps one entry per name: a session that takes over another's role (a restart, a move to
// another account, a new session given the same name) writes a file of its own, and the older one
// stays behind. name gives the name an entry goes by; entries without one ("" or the placeholder
// "Session <id>") are all kept. The order is kept.
func Unify(entries []Entry, name func(Entry) string) []Entry {
	newest := map[string]int{}
	key := func(e Entry) string {
		n := strings.ToLower(strings.Join(strings.Fields(name(e)), " "))
		if n == "" || strings.HasPrefix(n, "session ") {
			return ""
		}
		return n
	}
	for i, e := range entries {
		k := key(e)
		if k == "" {
			continue
		}
		if j, ok := newest[k]; !ok || e.Modified > entries[j].Modified {
			newest[k] = i
		}
	}
	out := make([]Entry, 0, len(entries))
	for i, e := range entries {
		if k := key(e); k == "" || newest[k] == i {
			out = append(out, e)
		}
	}
	return out
}

// Hide hides one "waiting for you" item of a source (a session id, or UserSource).
func Hide(project, source, item string) error {
	if source != UserSource && !ValidStem(source) {
		return errors.New("invalid source")
	}
	item = text(item)
	if item == "" {
		return errors.New("empty item")
	}
	dir, err := safeDir(project)
	if err != nil {
		return err
	}
	if dir == "" {
		return errors.New("the project has no work queue")
	}
	defer lockDir(dir)()
	// Forget hidden items their source dropped, so the same text written again shows.
	_, hidden := read(dir, readHidden(dir))
	for _, s := range hidden[source] {
		if s == item {
			return writeHidden(dir, hidden)
		}
	}
	hidden[source] = append(hidden[source], item)
	return writeHidden(dir, hidden)
}

// HasTask reports whether a session's file lists a task with this id.
func HasTask(project, sessionID, taskID string) bool {
	_, ok := TaskOf(project, sessionID, taskID)
	return ok
}

// TaskOf returns a session's task with this id, as its file lists it now.
func TaskOf(project, sessionID, taskID string) (Task, bool) {
	if !ValidStem(sessionID) {
		return Task{}, false
	}
	dir, err := safeDir(project)
	if err != nil || dir == "" {
		return Task{}, false
	}
	raw, err := readJSON(filepath.Join(dir, sessionID+".json"))
	if err != nil {
		return Task{}, false
	}
	for _, t := range tasks(raw["compiti"]) {
		if t.ID == taskID {
			return t, true
		}
	}
	return Task{}, false
}

// Ensure makes the project's queue folder, with a .gitignore of "*" so the
// queue never reaches a commit; "" when it cannot be written.
// The folders it makes must stay inside the project: what exists of the path
// is resolved first (links and junctions), and checked again once made.
func Ensure(project string) string { return ensureSub(project, Dir(project)) }

// ensureSub is Ensure for any folder of the project's .godcli.
func ensureSub(project, dir string) string {
	if !validProject(project) {
		return ""
	}
	realProject, err := safepath.Real(project)
	if err != nil {
		return ""
	}
	if real, err := safepath.RealPrefix(dir); err != nil || !inside(realProject, real) {
		return ""
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return ""
	}
	if d, err := safeSub(project, dir); err != nil || d == "" {
		return ""
	}
	ignore := filepath.Join(dir, ".gitignore")
	if f, err := os.OpenFile(ignore, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644); err == nil {
		_, _ = f.WriteString("*\n")
		f.Close()
	}
	return dir
}

// MessagePrefix starts the messages the queue panel sends to a session.
const MessagePrefix = "[GodCLI queue]"

// Rules are the work-queue rules to add to a Claude session's system prompt
// (claude --append-system-prompt). name is how the session is shown; "" uses
// the start of its id. It makes the queue folder; "" when the project has no
// usable folder (the session starts anyway, without the rules).
func Rules(project, sessionID, name string) string {
	if !ValidStem(sessionID) {
		return ""
	}
	dir := Ensure(project)
	if dir == "" {
		return ""
	}
	return queueRules(dir, sessionID, name)
}

func queueRules(dir, sessionID, name string) string {
	if name = text(name); name == "" {
		short := sessionID
		if len(short) > 8 {
			short = short[:8]
		}
		name = "Session " + short
	}
	name = strings.ReplaceAll(name, `"`, "'")
	own := filepath.Join(dir, sessionID+".json")
	project2 := filepath.Join(dir, ProjectFile)
	return "# Work queue\n" +
		"GodCLI shows the person a queue panel with what each session of this project is doing. You are the session \"" + name + "\"; " +
		"your part is the file " + own + ", and you write only that file, never another session's. " +
		"What you are doing now comes from your turn plan, and GodCLI sees the messages that wait and your questions: do not write those here. " +
		"Write the file only when you put work off or take it up again, and when something waits for the person, as JSON: " +
		"{\"nome\": \"" + name + "\", \"aggiornata\": \"<dd/mm HH:MM from the clock>\", \"compiti\": [{\"id\": \"c1\", \"testo\": \"...\", \"stato\": \"inCoda\"}], \"attesa\": [\"...\"]}. " +
		"\"stato\" is \"inCorso\", \"inCoda\" or \"inPausa\"; each task keeps its short \"id\" for its whole life; " +
		"\"testo\" is one short sentence in the person's language; \"attesa\" lists what waits for the person's action. " +
		"Read the time from the clock, never guess it. If the person makes you the coordinator of the project, you also keep " + project2 + ": " +
		"{\"aggiornata\": \"...\", \"utente\": [...], \"domani\": {\"<session name>\": [...]}}. " +
		"A message that starts with \"" + MessagePrefix + "\" comes from the person's panel: \"pause\" means stop that task at the first safe point, " +
		"without leaving the project broken, mark it \"inPausa\" and go on with the rest; \"resume\" means take it up again in its place in the order " +
		"and mark it so. Confirm in one line."
}

// Request is the message the panel beside the chat sends a session to pause
// or resume one of its tasks, worded as CodeCLI's own ("[CodeCLI queue] pause
// task c1: «text»") with GodCLI's name, so either app's rules read it.
func Request(action string, task Task) (string, error) {
	if action != "pause" && action != "resume" {
		return "", errors.New("action must be pause or resume")
	}
	if !ValidStem(task.ID) {
		return "", errors.New("invalid task id")
	}
	return MessagePrefix + " " + action + " task " + task.ID + ": «" + text(task.Text) + "»", nil
}

// Command is the shorter message the palette's queue dialog sends to pause or resume a task.
func Command(action, taskID string) (string, error) {
	if action != "pause" && action != "resume" {
		return "", errors.New("action must be pause or resume")
	}
	if !ValidStem(taskID) {
		return "", errors.New("invalid task id")
	}
	return MessagePrefix + " " + action + " " + taskID, nil
}
