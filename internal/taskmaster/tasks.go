package taskmaster

import (
	"bytes"
	"encoding/json"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// Statuses and priorities task-master knows.
var (
	Statuses   = []string{"pending", "in-progress", "review", "done", "blocked", "deferred", "cancelled"}
	Priorities = []string{"critical", "high", "medium", "low"}
)

func oneOf(v string, list []string) bool {
	for _, s := range list {
		if s == v {
			return true
		}
	}
	return false
}

// Task is one task, or one subtask (id "3.2"), as the interface shows it.
type Task struct {
	ID           string   `json:"id"`
	Title        string   `json:"title"`
	Description  string   `json:"description"`
	Details      string   `json:"details"`
	TestStrategy string   `json:"testStrategy"`
	Status       string   `json:"status"`
	Priority     string   `json:"priority"`
	Dependencies []string `json:"dependencies"`
	Subtasks     []Task   `json:"subtasks,omitempty"`
	ParentID     string   `json:"parentId,omitempty"`
}

// TagInfo is one tag (task list) of the file.
type TagInfo struct {
	Name  string `json:"name"`
	Tasks int    `json:"tasks"`
	Done  int    `json:"done"`
}

// Board is the tasks of one tag.
type Board struct {
	// Exists is false while the project has no tasks.json yet.
	Exists  bool      `json:"exists"`
	Version string    `json:"version"`
	File    string    `json:"file"`
	Tag     string    `json:"tag"`
	Tags    []TagInfo `json:"tags"`
	Tasks   []Task    `json:"tasks"`
	// Next is the task to work on now ("" when none), as task-master next picks it.
	Next string `json:"next"`
}

const (
	shapeTagged = iota // {"master": {"tasks": [...], "metadata": {...}}, ...}
	shapeLegacy        // {"tasks": [...], "metadata": {...}}
	shapeArray         // [...]
)

// doc is tasks.json in one of its shapes, written back in the same one.
type doc struct {
	shape int
	top   *object
	nl    bool
}

var bom = []byte{0xEF, 0xBB, 0xBF}

func parseDoc(raw []byte) (*doc, error) {
	raw = bytes.TrimPrefix(raw, bom)
	d := &doc{nl: bytes.HasSuffix(raw, []byte("\n"))}
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return nil, ErrInvalid
	}
	if trimmed[0] == '[' {
		if _, err := objects(trimmed); err != nil {
			return nil, ErrInvalid
		}
		d.shape = shapeArray
		d.top = newObject()
		d.top.set("tasks", trimmed)
		return d, nil
	}
	top, err := parseObject(trimmed)
	if err != nil {
		return nil, ErrInvalid
	}
	d.top = top
	if isArray(top.get("tasks")) {
		d.shape = shapeLegacy
	} else {
		d.shape = shapeTagged
	}
	return d, nil
}

func isArray(raw json.RawMessage) bool {
	t := bytes.TrimSpace(raw)
	return len(t) > 0 && t[0] == '['
}

// newDoc is the file task-master would write for a first task.
func newDoc(now time.Time) *doc {
	tag := newObject()
	tag.set("tasks", json.RawMessage("[]"))
	meta := newObject()
	stamp := now.UTC().Format(time.RFC3339Nano)
	meta.setValue("created", stamp)
	meta.setValue("updated", stamp)
	meta.setValue("description", "Tasks for master context")
	tag.set("metadata", meta.marshal())
	top := newObject()
	top.set("master", tag.marshal())
	return &doc{shape: shapeTagged, top: top, nl: true}
}

// tags are the task lists, in the order of the file.
func (d *doc) tags() []string {
	if d.shape != shapeTagged {
		return []string{"master"}
	}
	var out []string
	for _, k := range d.top.keys {
		if o, err := parseObject(d.top.get(k)); err == nil && isArray(o.get("tasks")) {
			out = append(out, k)
		}
	}
	return out
}

// pickTag is the tag asked for, else the current one, else master, else the first.
func (d *doc) pickTag(want, current string) (string, error) {
	tags := d.tags()
	if want != "" {
		if oneOf(want, tags) {
			return want, nil
		}
		return "", ErrTagNotFound
	}
	for _, c := range []string{current, "master"} {
		if c != "" && oneOf(c, tags) {
			return c, nil
		}
	}
	if len(tags) > 0 {
		return tags[0], nil
	}
	return "master", nil
}

// load gives the tag's object and its tasks.
func (d *doc) load(tag string) (*object, []*object, error) {
	c := d.top
	if d.shape == shapeTagged {
		raw := d.top.get(tag)
		if raw == nil {
			return newObject(), nil, nil
		}
		o, err := parseObject(raw)
		if err != nil {
			return nil, nil, ErrInvalid
		}
		c = o
	}
	raw := c.get("tasks")
	if raw == nil {
		return c, nil, nil
	}
	list, err := objects(raw)
	if err != nil {
		return nil, nil, ErrInvalid
	}
	return c, list, nil
}

// store puts the tag's tasks back; its metadata.updated follows, as task-master does.
func (d *doc) store(tag string, c *object, list []*object, now time.Time) {
	c.set("tasks", marshalObjects(list))
	if d.shape == shapeTagged {
		if meta, err := parseObject(c.get("metadata")); err == nil && meta.has("updated") {
			meta.setValue("updated", now.UTC().Format(time.RFC3339Nano))
			c.set("metadata", meta.marshal())
		}
		d.top.set(tag, c.marshal())
	}
}

func (d *doc) bytes() []byte {
	var out []byte
	if d.shape == shapeArray {
		var b bytes.Buffer
		_ = json.Compact(&b, d.top.get("tasks"))
		out = pretty(b.Bytes())
	} else {
		out = pretty(d.top.marshal())
	}
	if d.nl {
		out = append(out, '\n')
	}
	return out
}

// idText is an id written as a number or a string.
func idText(raw json.RawMessage) string {
	t := bytes.TrimSpace(raw)
	if len(t) == 0 {
		return ""
	}
	if t[0] == '"' {
		var s string
		_ = json.Unmarshal(t, &s)
		return strings.TrimSpace(s)
	}
	var n json.Number
	if json.Unmarshal(t, &n) == nil {
		return n.String()
	}
	return ""
}

// depIDs reads dependencies; in a subtask a number is a sibling ("3.2"), as in task-master.
func depIDs(raw json.RawMessage, parent string) []string {
	var items []json.RawMessage
	if json.Unmarshal(raw, &items) != nil {
		return []string{}
	}
	out := make([]string, 0, len(items))
	for _, it := range items {
		id := idText(it)
		if id == "" {
			continue
		}
		t := bytes.TrimSpace(it)
		if parent != "" && t[0] != '"' && !strings.Contains(id, ".") {
			id = parent + "." + id
		}
		out = append(out, id)
	}
	return out
}

// fullSubID is a subtask's id with its parent's in front.
func fullSubID(parent, local string) string {
	if strings.Contains(local, ".") {
		return local
	}
	return parent + "." + local
}

func toTask(o *object, parent string) Task {
	t := Task{
		ID:           idText(o.get("id")),
		Title:        o.str("title"),
		Description:  o.str("description"),
		Details:      o.str("details"),
		TestStrategy: o.str("testStrategy"),
		Status:       o.str("status"),
		Priority:     o.str("priority"),
		Dependencies: depIDs(o.get("dependencies"), parent),
		ParentID:     parent,
	}
	if t.TestStrategy == "" {
		t.TestStrategy = o.str("test_strategy")
	}
	if t.Status == "" {
		t.Status = "pending"
	}
	if parent != "" {
		t.ID = fullSubID(parent, t.ID)
	} else {
		if t.Priority == "" {
			t.Priority = "medium"
		}
		if subs, err := objects(o.get("subtasks")); err == nil {
			for _, s := range subs {
				t.Subtasks = append(t.Subtasks, toTask(s, t.ID))
			}
		}
	}
	return t
}

func toTasks(list []*object) []Task {
	out := make([]Task, 0, len(list))
	for _, o := range list {
		out = append(out, toTask(o, ""))
	}
	return out
}

func doneStatus(s string) bool { return s == "done" || s == "completed" }

var priorityRank = map[string]int{"critical": 4, "high": 3, "medium": 2, "low": 1}

// idParts compares ids such as "3", "3.2", "10" by their numbers.
func idLess(a, b string) bool {
	pa, pb := strings.Split(a, "."), strings.Split(b, ".")
	for i := 0; i < len(pa) || i < len(pb); i++ {
		var x, y int
		if i < len(pa) {
			x, _ = strconv.Atoi(pa[i])
		}
		if i < len(pb) {
			y, _ = strconv.Atoi(pb[i])
		}
		if x != y {
			return x < y
		}
	}
	return a < b
}

// nextTask is what task-master next picks: first a ready subtask of a task in
// progress, else a ready task; higher priority first, then fewer dependencies, then id.
func nextTask(tasks []Task) string {
	done := map[string]bool{}
	for _, t := range tasks {
		if doneStatus(t.Status) {
			done[t.ID] = true
		}
		for _, s := range t.Subtasks {
			if doneStatus(s.Status) {
				done[s.ID] = true
			}
		}
	}
	ready := func(t Task) bool {
		if t.Status != "pending" && t.Status != "in-progress" {
			return false
		}
		for _, d := range t.Dependencies {
			if !done[d] {
				return false
			}
		}
		return true
	}
	type cand struct {
		id   string
		prio int
		deps int
	}
	best := func(cs []cand) string {
		if len(cs) == 0 {
			return ""
		}
		sort.SliceStable(cs, func(i, j int) bool {
			if cs[i].prio != cs[j].prio {
				return cs[i].prio > cs[j].prio
			}
			if cs[i].deps != cs[j].deps {
				return cs[i].deps < cs[j].deps
			}
			return idLess(cs[i].id, cs[j].id)
		})
		return cs[0].id
	}
	var subs []cand
	for _, t := range tasks {
		if t.Status != "in-progress" {
			continue
		}
		for _, s := range t.Subtasks {
			if ready(s) {
				p := s.Priority
				if p == "" {
					p = t.Priority
				}
				subs = append(subs, cand{s.ID, priorityRank[p], len(s.Dependencies)})
			}
		}
	}
	if id := best(subs); id != "" {
		return id
	}
	var tops []cand
	for _, t := range tasks {
		if ready(t) {
			tops = append(tops, cand{t.ID, priorityRank[t.Priority], len(t.Dependencies)})
		}
	}
	return best(tops)
}

func tagInfo(d *doc) []TagInfo {
	var out []TagInfo
	for _, tag := range d.tags() {
		_, list, err := d.load(tag)
		if err != nil {
			continue
		}
		info := TagInfo{Name: tag, Tasks: len(list)}
		for _, o := range list {
			if doneStatus(o.str("status")) {
				info.Done++
			}
		}
		out = append(out, info)
	}
	if out == nil {
		out = []TagInfo{}
	}
	return out
}

// Patch is a change to one task: only the fields sent change.
type Patch struct {
	Status       *string   `json:"status"`
	Title        *string   `json:"title"`
	Description  *string   `json:"description"`
	Details      *string   `json:"details"`
	TestStrategy *string   `json:"testStrategy"`
	Priority     *string   `json:"priority"`
	Dependencies *[]string `json:"dependencies"`
}

// OnlyStatus reports a patch that changes the status and nothing else.
func (p Patch) OnlyStatus() bool {
	return p.Status != nil && p.Title == nil && p.Description == nil && p.Details == nil && p.TestStrategy == nil && p.Priority == nil && p.Dependencies == nil
}

// NewTask is a task (or, with ParentID, a subtask) to add.
type NewTask struct {
	Title        string   `json:"title"`
	Description  string   `json:"description"`
	Details      string   `json:"details"`
	TestStrategy string   `json:"testStrategy"`
	Priority     string   `json:"priority"`
	Dependencies []string `json:"dependencies"`
	ParentID     string   `json:"parentId"`
}

// Lengths, in characters.
const (
	maxTitle = 300
	maxDesc  = 20_000
	maxLong  = 200_000
	maxDeps  = 100
)

func checkText(s *string, max int, required bool) error {
	if s == nil {
		return nil
	}
	v := strings.TrimSpace(*s)
	if required && v == "" {
		return ErrTitleRequired
	}
	if !utf8.ValidString(v) || utf8.RuneCountInString(v) > max || strings.ContainsRune(v, 0) {
		return ErrFieldInvalid
	}
	*s = v
	return nil
}

func (p *Patch) validate() error {
	if p.Status != nil && !oneOf(*p.Status, Statuses) {
		return ErrStatusInvalid
	}
	if p.Priority != nil && !oneOf(*p.Priority, Priorities) {
		return ErrPriorityInvalid
	}
	if err := checkText(p.Title, maxTitle, true); err != nil {
		return err
	}
	for _, f := range []*string{p.Description} {
		if err := checkText(f, maxDesc, false); err != nil {
			return err
		}
	}
	for _, f := range []*string{p.Details, p.TestStrategy} {
		if err := checkText(f, maxLong, false); err != nil {
			return err
		}
	}
	return nil
}

func (n *NewTask) validate() error {
	if n.Priority == "" {
		n.Priority = "medium"
	}
	if !oneOf(n.Priority, Priorities) {
		return ErrPriorityInvalid
	}
	if err := checkText(&n.Title, maxTitle, true); err != nil {
		return err
	}
	if err := checkText(&n.Description, maxDesc, false); err != nil {
		return err
	}
	for _, f := range []*string{&n.Details, &n.TestStrategy} {
		if err := checkText(f, maxLong, false); err != nil {
			return err
		}
	}
	return nil
}

// allIDs is every task and subtask id of a list.
func allIDs(list []*object) map[string]bool {
	ids := map[string]bool{}
	for _, t := range toTasks(list) {
		ids[t.ID] = true
		for _, s := range t.Subtasks {
			ids[s.ID] = true
		}
	}
	return ids
}

// cleanDeps checks dependencies: known ids, not the task itself, no repeats.
func cleanDeps(deps []string, self string, known map[string]bool) ([]string, error) {
	if len(deps) > maxDeps {
		return nil, ErrDependencyInvalid
	}
	seen := map[string]bool{}
	out := []string{}
	for _, d := range deps {
		d = strings.TrimSpace(d)
		if d == "" || d == self || !known[d] {
			return nil, ErrDependencyInvalid
		}
		if !seen[d] {
			seen[d] = true
			out = append(out, d)
		}
	}
	return out, nil
}

// depsJSON writes dependencies as task-master does: numbers for tasks, and in a
// subtask a number for a sibling, the full id ("4.1", "5") for anything else.
func depsJSON(deps []string, parent string) json.RawMessage {
	items := make([]any, 0, len(deps))
	for _, d := range deps {
		if parent != "" {
			if rest, ok := strings.CutPrefix(d, parent+"."); ok && isNumber(rest) {
				items = append(items, json.Number(rest))
			} else {
				items = append(items, d)
			}
			continue
		}
		if isNumber(d) {
			items = append(items, json.Number(d))
		} else {
			items = append(items, d)
		}
	}
	return encode(items)
}

func isNumber(s string) bool {
	if s == "" || len(s) > 9 {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

// splitID is "3" -> ("3", "") and "3.2" -> ("3", "2").
func splitID(id string) (string, string, bool) {
	top, sub, has := strings.Cut(id, ".")
	if top == "" || (has && (sub == "" || strings.Contains(sub, "."))) {
		return "", "", false
	}
	return top, sub, true
}

// edit finds a task or subtask by id and changes it in place.
func edit(list []*object, id string, fn func(o *object, parent string) error) error {
	top, sub, ok := splitID(id)
	if !ok {
		return ErrTaskNotFound
	}
	for _, o := range list {
		if idText(o.get("id")) != top {
			continue
		}
		if sub == "" {
			return fn(o, "")
		}
		subs, err := objects(o.get("subtasks"))
		if err != nil {
			return ErrTaskNotFound
		}
		for _, s := range subs {
			if l := idText(s.get("id")); l == sub || l == id {
				if err := fn(s, top); err != nil {
					return err
				}
				o.set("subtasks", marshalObjects(subs))
				return nil
			}
		}
		return ErrTaskNotFound
	}
	return ErrTaskNotFound
}

// apply changes one task; a task set to done takes its subtasks along, as task-master set-status does.
func apply(list []*object, id string, p Patch) error {
	known := allIDs(list)
	return edit(list, id, func(o *object, parent string) error {
		if p.Dependencies != nil {
			deps, err := cleanDeps(*p.Dependencies, id, known)
			if err != nil {
				return err
			}
			o.set("dependencies", depsJSON(deps, parent))
		}
		for _, f := range []struct {
			key string
			v   *string
		}{{"title", p.Title}, {"description", p.Description}, {"details", p.Details}, {"testStrategy", p.TestStrategy}, {"priority", p.Priority}, {"status", p.Status}} {
			if f.v != nil {
				o.setValue(f.key, *f.v)
			}
		}
		if p.Status != nil && *p.Status == "done" && parent == "" {
			if subs, err := objects(o.get("subtasks")); err == nil && len(subs) > 0 {
				for _, s := range subs {
					s.setValue("status", "done")
				}
				o.set("subtasks", marshalObjects(subs))
			}
		}
		return nil
	})
}

func maxID(list []*object) int {
	n := 0
	for _, o := range list {
		id := idText(o.get("id"))
		if i := strings.LastIndex(id, "."); i >= 0 {
			id = id[i+1:]
		}
		if v, err := strconv.Atoi(id); err == nil && v > n {
			n = v
		}
	}
	return n
}

// add appends a task (or subtask) with the next free id and returns its id.
func add(list []*object, n NewTask) ([]*object, string, error) {
	known := allIDs(list)
	if n.ParentID == "" {
		deps, err := cleanDeps(n.Dependencies, "", known)
		if err != nil {
			return nil, "", err
		}
		id := strconv.Itoa(maxID(list) + 1)
		o := newObject()
		o.set("id", json.RawMessage(id))
		o.setValue("title", n.Title)
		o.setValue("description", n.Description)
		o.setValue("details", n.Details)
		o.setValue("testStrategy", n.TestStrategy)
		o.setValue("priority", n.Priority)
		o.set("dependencies", depsJSON(deps, ""))
		o.setValue("status", "pending")
		o.set("subtasks", json.RawMessage("[]"))
		return append(list, o), id, nil
	}
	if strings.Contains(n.ParentID, ".") {
		return nil, "", ErrTaskNotFound
	}
	var created string
	err := edit(list, n.ParentID, func(p *object, _ string) error {
		subs, err := objects(p.get("subtasks"))
		if err != nil {
			subs = nil
		}
		local := strconv.Itoa(maxID(subs) + 1)
		created = n.ParentID + "." + local
		deps, err := cleanDeps(n.Dependencies, created, known)
		if err != nil {
			return err
		}
		o := newObject()
		o.set("id", json.RawMessage(local))
		o.setValue("title", n.Title)
		o.setValue("description", n.Description)
		o.setValue("details", n.Details)
		o.setValue("status", "pending")
		o.set("dependencies", depsJSON(deps, n.ParentID))
		if n.TestStrategy != "" {
			o.setValue("testStrategy", n.TestStrategy)
		}
		p.set("subtasks", marshalObjects(append(subs, o)))
		return nil
	})
	if err != nil {
		return nil, "", err
	}
	return list, created, nil
}
