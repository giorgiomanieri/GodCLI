// Package taskmaster reads and changes a project's task-master-ai tasks
// (.taskmaster/tasks/tasks.json) and runs the installed task-master CLI for
// init and parse-prd. See docs/TASKMASTER.md.
package taskmaster

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/giorgiomanieri/godcli/internal/safepath"
)

// Error is a refusal with its HTTP status and code.
type Error struct {
	Status  int
	Code    string
	Message string
}

func (e *Error) Error() string { return e.Message }

var (
	ErrOutside           = &Error{http.StatusBadRequest, "PATH_INVALID", "the .taskmaster folder leads outside the project"}
	ErrNotInitialized    = &Error{http.StatusConflict, "NOT_INITIALIZED", "task-master is not set up in this project"}
	ErrInitialized       = &Error{http.StatusConflict, "ALREADY_INITIALIZED", "task-master is already set up in this project"}
	ErrNoTasks           = &Error{http.StatusNotFound, "TASKS_NOT_FOUND", "the project has no tasks.json"}
	ErrInvalid           = &Error{http.StatusUnprocessableEntity, "TASKS_INVALID", "tasks.json is not valid JSON in a task-master format"}
	ErrTooLarge          = &Error{http.StatusRequestEntityTooLarge, "TOO_LARGE", "the file is too large"}
	ErrNotRegular        = &Error{http.StatusBadRequest, "PATH_INVALID", "not a regular file"}
	ErrTagNotFound       = &Error{http.StatusNotFound, "TAG_NOT_FOUND", "no task list with that tag"}
	ErrTagInvalid        = &Error{http.StatusBadRequest, "TAG_INVALID", "tag not allowed"}
	ErrTaskNotFound      = &Error{http.StatusNotFound, "TASK_NOT_FOUND", "no task with that id"}
	ErrStatusInvalid     = &Error{http.StatusBadRequest, "STATUS_INVALID", "unknown status"}
	ErrPriorityInvalid   = &Error{http.StatusBadRequest, "PRIORITY_INVALID", "unknown priority"}
	ErrTitleRequired     = &Error{http.StatusBadRequest, "TITLE_REQUIRED", "the title is empty"}
	ErrFieldInvalid      = &Error{http.StatusBadRequest, "FIELD_INVALID", "a field is too long or not text"}
	ErrDependencyInvalid = &Error{http.StatusBadRequest, "DEPENDENCY_INVALID", "a dependency is unknown, repeated too often or the task itself"}
	ErrPRDName           = &Error{http.StatusBadRequest, "PRD_NAME_INVALID", "a PRD is a .txt or .md name in .taskmaster/docs"}
	ErrPRDNotFound       = &Error{http.StatusNotFound, "PRD_NOT_FOUND", "no PRD with that name"}
	ErrNotInstalled      = &Error{http.StatusConflict, "NOT_INSTALLED", "task-master is not installed: npm install -g task-master-ai"}
	ErrBusy              = &Error{http.StatusConflict, "JOB_RUNNING", "task-master is already running in this project"}
	ErrTasksExist        = &Error{http.StatusConflict, "TASKS_EXIST", "the list has tasks: choose append or replace"}
	ErrOptionInvalid     = &Error{http.StatusBadRequest, "OPTION_INVALID", "option not allowed"}
	ErrLocked            = &Error{http.StatusConflict, "FILE_LOCKED", "tasks.json is in use by another program: try again"}
)

// AsError is err as a refusal, when it is one.
func AsError(err error) (*Error, bool) {
	var e *Error
	ok := errors.As(err, &e)
	return e, ok
}

// Sizes.
const (
	maxTasksFile = 16 << 20
	maxPRD       = 1 << 20
	maxOutput    = 64 << 10
)

// TasksFile is where task-master keeps the tasks, from the project folder.
const TasksFile = ".taskmaster/tasks/tasks.json"

// InstallCommand installs the CLI (the interface shows it; GodCLI never runs it).
const InstallCommand = "npm install -g task-master-ai"

// DocsURL is task-master's documentation.
const DocsURL = "https://github.com/eyaltoledano/claude-task-master"

// Service is the TaskMaster block. Project folders reach it already confined
// to the user's projects (the routes check them).
type Service struct {
	ctx context.Context

	mu    sync.Mutex
	locks map[string]*sync.Mutex
	jobs  map[string]*Job

	// Replaced in tests.
	lookPath func(string) (string, error)
	now      func() time.Time
	// scratch holds the empty home folder init runs with.
	scratch string

	verMu  sync.Mutex
	verFor string
	ver    string
	verAt  time.Time
}

// New is the service; ctx ends its processes, scratch is a folder of GodCLI's own (data dir).
func New(ctx context.Context, scratch string) *Service {
	return &Service{ctx: ctx, locks: map[string]*sync.Mutex{}, jobs: map[string]*Job{}, lookPath: lookPath, now: time.Now, scratch: scratch}
}

func key(p string) string {
	if runtime.GOOS == "windows" {
		return strings.ToLower(p)
	}
	return p
}

func within(root, p string) bool {
	root, p = key(filepath.Clean(root)), key(filepath.Clean(p))
	if root == p {
		return true
	}
	prefix := root
	if !strings.HasSuffix(prefix, string(filepath.Separator)) {
		prefix += string(filepath.Separator)
	}
	return strings.HasPrefix(p, prefix)
}

// inside is root joined with rel, links followed, refused when it leaves root.
func inside(root string, rel ...string) (string, error) {
	p := filepath.Join(append([]string{root}, rel...)...)
	real, err := safepath.RealPrefix(p)
	if err != nil {
		return "", err
	}
	if !within(root, real) {
		return "", ErrOutside
	}
	return real, nil
}

func (s *Service) lock(path string) func() {
	s.mu.Lock()
	m, ok := s.locks[key(path)]
	if !ok {
		m = &sync.Mutex{}
		s.locks[key(path)] = m
	}
	s.mu.Unlock()
	m.Lock()
	return m.Unlock
}

// readRegular reads a regular file of at most max bytes; its version is its time and size.
func readRegular(path string, max int64) ([]byte, string, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, "", err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return nil, "", err
	}
	if !fi.Mode().IsRegular() {
		return nil, "", ErrNotRegular
	}
	if fi.Size() > max {
		return nil, "", ErrTooLarge
	}
	data, err := io.ReadAll(io.LimitReader(f, max+1))
	if err != nil {
		return nil, "", err
	}
	if int64(len(data)) > max {
		return nil, "", ErrTooLarge
	}
	return data, version(fi), nil
}

func version(fi os.FileInfo) string {
	return fmt.Sprintf("%x-%x", fi.ModTime().UnixNano(), fi.Size())
}

// atomicWrite writes next to the file and renames over it.
func atomicWrite(target string, data []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(target), ".godcli-*.tmp")
	if err != nil {
		return err
	}
	name := tmp.Name()
	_, werr := tmp.Write(data)
	if werr == nil {
		werr = tmp.Sync()
	}
	if cerr := tmp.Close(); werr == nil {
		werr = cerr
	}
	if werr != nil {
		os.Remove(name)
		return werr
	}
	if err := os.Rename(name, target); err != nil {
		os.Remove(name)
		return ErrLocked
	}
	return nil
}

func (s *Service) initialized(root string) (string, bool, error) {
	dir, err := inside(root, ".taskmaster")
	if err != nil {
		return "", false, err
	}
	fi, err := os.Stat(dir)
	return dir, err == nil && fi.IsDir(), nil
}

// currentTag is the tag task-master works on (.taskmaster/state.json).
func currentTag(root string) string {
	p, err := inside(root, ".taskmaster", "state.json")
	if err != nil {
		return ""
	}
	data, _, err := readRegular(p, 1<<20)
	if err != nil {
		return ""
	}
	o, err := parseObject(data)
	if err != nil {
		return ""
	}
	return o.str("currentTag")
}

var tagName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,63}$`)

func checkTag(tag string) error {
	if tag != "" && !tagName.MatchString(tag) {
		return ErrTagInvalid
	}
	return nil
}

// TasksVersion is tasks.json's version ("" when there is none): the interface
// asks the board again only when it changes.
func (s *Service) TasksVersion(root string) string {
	p, err := inside(root, filepath.FromSlash(TasksFile))
	if err != nil {
		return ""
	}
	fi, err := os.Stat(p)
	if err != nil || !fi.Mode().IsRegular() {
		return ""
	}
	return version(fi)
}

func (s *Service) read(root string) (string, *doc, string, error) {
	p, err := inside(root, filepath.FromSlash(TasksFile))
	if err != nil {
		return "", nil, "", err
	}
	data, ver, err := readRegular(p, maxTasksFile)
	if err != nil {
		return p, nil, "", err
	}
	d, err := parseDoc(data)
	if err != nil {
		return p, nil, "", err
	}
	return p, d, ver, nil
}

func board(d *doc, tag, ver string) (Board, error) {
	_, list, err := d.load(tag)
	if err != nil {
		return Board{}, err
	}
	tasks := toTasks(list)
	return Board{Exists: true, Version: ver, File: TasksFile, Tag: tag, Tags: tagInfo(d), Tasks: tasks, Next: nextTask(tasks)}, nil
}

func emptyBoard(tag string) Board {
	if tag == "" {
		tag = "master"
	}
	return Board{File: TasksFile, Tag: tag, Tags: []TagInfo{}, Tasks: []Task{}}
}

// Board is the tasks of a tag (the current one when tag is "").
func (s *Service) Board(root, tag string) (Board, error) {
	if err := checkTag(tag); err != nil {
		return Board{}, err
	}
	_, d, ver, err := s.read(root)
	if errors.Is(err, os.ErrNotExist) {
		return emptyBoard(tag), nil
	}
	if err != nil {
		return Board{}, err
	}
	t, err := d.pickTag(tag, currentTag(root))
	if err != nil {
		return Board{}, err
	}
	return board(d, t, ver)
}

// change reads tasks.json, lets fn change one tag's list and writes it back atomically.
func (s *Service) change(root, tag string, create bool, fn func(list []*object) ([]*object, error)) (Board, error) {
	if err := checkTag(tag); err != nil {
		return Board{}, err
	}
	p, err := inside(root, filepath.FromSlash(TasksFile))
	if err != nil {
		return Board{}, err
	}
	defer s.lock(p)()
	_, d, _, err := s.read(root)
	if errors.Is(err, os.ErrNotExist) {
		if !create {
			return Board{}, ErrNoTasks
		}
		if _, ok, err := s.initialized(root); err != nil {
			return Board{}, err
		} else if !ok {
			return Board{}, ErrNotInitialized
		}
		if tag != "" && tag != "master" {
			return Board{}, ErrTagNotFound
		}
		d = newDoc(s.now())
	} else if err != nil {
		return Board{}, err
	}
	t, err := d.pickTag(tag, currentTag(root))
	if err != nil {
		return Board{}, err
	}
	c, list, err := d.load(t)
	if err != nil {
		return Board{}, err
	}
	list, err = fn(list)
	if err != nil {
		return Board{}, err
	}
	d.store(t, c, list, s.now())
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return Board{}, err
	}
	// The folders may have become links meanwhile: check again before writing.
	if again, err := inside(root, filepath.FromSlash(TasksFile)); err != nil || key(again) != key(p) {
		return Board{}, ErrOutside
	}
	if err := atomicWrite(p, d.bytes()); err != nil {
		return Board{}, err
	}
	fi, err := os.Stat(p)
	if err != nil {
		return Board{}, err
	}
	return board(d, t, version(fi))
}

// Update changes one task (or subtask, "3.2").
func (s *Service) Update(root, tag, id string, p Patch) (Board, error) {
	if err := p.validate(); err != nil {
		return Board{}, err
	}
	return s.change(root, tag, false, func(list []*object) ([]*object, error) {
		return list, apply(list, id, p)
	})
}

// Create adds a task (or a subtask) and returns the board and the new id.
func (s *Service) Create(root, tag string, n NewTask) (Board, string, error) {
	if err := n.validate(); err != nil {
		return Board{}, "", err
	}
	var id string
	b, err := s.change(root, tag, true, func(list []*object) ([]*object, error) {
		out, created, err := add(list, n)
		id = created
		return out, err
	})
	return b, id, err
}

// PRDFile is a requirements document in .taskmaster/docs.
type PRDFile struct {
	Name  string `json:"name"`
	Size  int64  `json:"size"`
	Mtime int64  `json:"mtime"`
}

var (
	prdName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9 _.-]{0,99}\.(txt|md)$`)
	device  = regexp.MustCompile(`(?i)^(con|prn|aux|nul|conin\$|conout\$|com[0-9¹²³]|lpt[0-9¹²³])$`)
)

func checkPRDName(name string) error {
	base, _, _ := strings.Cut(name, ".")
	if !prdName.MatchString(name) || strings.Contains(name, "..") || device.MatchString(strings.TrimSpace(base)) {
		return ErrPRDName
	}
	return nil
}

func (s *Service) prds(root string) []PRDFile {
	out := []PRDFile{}
	dir, err := inside(root, ".taskmaster", "docs")
	if err != nil {
		return out
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return out
	}
	for _, e := range entries {
		if checkPRDName(e.Name()) != nil || !e.Type().IsRegular() {
			continue
		}
		fi, err := e.Info()
		if err != nil {
			continue
		}
		out = append(out, PRDFile{Name: e.Name(), Size: fi.Size(), Mtime: fi.ModTime().UnixMilli()})
		if len(out) >= 200 {
			break
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Mtime > out[j].Mtime })
	return out
}

func (s *Service) prdPath(root, name string) (string, error) {
	if err := checkPRDName(name); err != nil {
		return "", err
	}
	return inside(root, ".taskmaster", "docs", name)
}

// ReadPRD is a PRD's text.
func (s *Service) ReadPRD(root, name string) (string, error) {
	p, err := s.prdPath(root, name)
	if err != nil {
		return "", err
	}
	data, _, err := readRegular(p, maxPRD)
	if errors.Is(err, os.ErrNotExist) {
		return "", ErrPRDNotFound
	}
	return string(data), err
}

// WritePRD saves a PRD (made or replaced) in .taskmaster/docs.
func (s *Service) WritePRD(root, name, content string) (PRDFile, error) {
	if len(content) > maxPRD || strings.ContainsRune(content, 0) {
		return PRDFile{}, ErrTooLarge
	}
	if _, ok, err := s.initialized(root); err != nil {
		return PRDFile{}, err
	} else if !ok {
		return PRDFile{}, ErrNotInitialized
	}
	p, err := s.prdPath(root, name)
	if err != nil {
		return PRDFile{}, err
	}
	defer s.lock(p)()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return PRDFile{}, err
	}
	if again, err := s.prdPath(root, name); err != nil || key(again) != key(p) {
		return PRDFile{}, ErrOutside
	}
	if fi, err := os.Lstat(p); err == nil && !fi.Mode().IsRegular() {
		return PRDFile{}, ErrNotRegular
	}
	if err := atomicWrite(p, []byte(content)); err != nil {
		return PRDFile{}, err
	}
	fi, err := os.Stat(p)
	if err != nil {
		return PRDFile{}, err
	}
	return PRDFile{Name: name, Size: fi.Size(), Mtime: fi.ModTime().UnixMilli()}, nil
}

// Status is the state of task-master in a project.
type Status struct {
	Installed      bool      `json:"installed"`
	Version        string    `json:"version"`
	Initialized    bool      `json:"initialized"`
	HasTasks       bool      `json:"hasTasks"`
	TasksVersion   string    `json:"tasksVersion"`
	PRDs           []PRDFile `json:"prds"`
	Job            *Job      `json:"job"`
	InstallCommand string    `json:"installCommand"`
	DocsURL        string    `json:"docsUrl"`
}

// Status reads the project's state; probe lets it run "task-master --version"
// (otherwise only a version already known is given).
func (s *Service) Status(root string, probe bool) (Status, error) {
	_, ok, err := s.initialized(root)
	if err != nil {
		return Status{}, err
	}
	st := Status{Initialized: ok, PRDs: s.prds(root), InstallCommand: InstallCommand, DocsURL: DocsURL}
	st.TasksVersion = s.TasksVersion(root)
	st.HasTasks = st.TasksVersion != ""
	if bin, err := s.lookPath("task-master"); err == nil {
		st.Installed = true
		st.Version = s.cliVersion(bin, probe)
	}
	if j, ok := s.Job(root); ok {
		st.Job = &j
	}
	return st, nil
}
