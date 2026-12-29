package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/giorgiomanieri/godcli/internal/agentcfg"
	"github.com/giorgiomanieri/godcli/internal/chat"
	"github.com/giorgiomanieri/godcli/internal/cloudrun"
	"github.com/giorgiomanieri/godcli/internal/gitcli"
	"github.com/giorgiomanieri/godcli/internal/screen"
	"github.com/giorgiomanieri/godcli/internal/sidebar"
	"github.com/giorgiomanieri/godcli/internal/terminals"
)

// What decides which files leave this computer is chosen only on this computer.
func init() {
	internalPaths = append(internalPaths, "/api/cloudruns/config", "/api/cloudruns/remove", "/api/cloudruns/repo")
}

type cloudRoutes struct {
	svc *cloudrun.Service
	mcp *mcpRoutes

	mu sync.Mutex
	// opening is the terminal of a cloud session being started, by project: the user may have to confirm there.
	opening map[string]string
	// asks is what Claude asks in that terminal, trouble why a session did not start.
	asks    map[string]cloudAsk
	trouble map[string]string
	chat    *chat.Service
	ctx     context.Context
}

// cloudAsk is a question of the terminal that the window shows with its choices.
type cloudAsk struct {
	ID     string         `json:"id"`
	Prompt *screen.Prompt `json:"prompt"`
}

var cloudIDRE = regexp.MustCompile(`session_[A-Za-z0-9]{16,64}`)

// registerCloudRuns registers /api/cloudruns and works the queues (package cloudrun).
func registerCloudRuns(mux *http.ServeMux, a *authRoutes, d Deps, m *mcpRoutes) *cloudrun.Service {
	if d.DataDir == "" || d.Terminals == nil || d.Ctx == nil {
		return nil
	}
	c := &cloudRoutes{mcp: m, opening: map[string]string{}, asks: map[string]cloudAsk{}, trouble: map[string]string{}, chat: d.Chat, ctx: d.Ctx}
	acfg := agentcfg.New(d.DB, d.DataDir)
	c.svc = &cloudrun.Service{
		DB: d.DB, Dir: filepath.Join(d.DataDir, "cloud"), Git: gitcli.Find(),
		Private: repoIsPrivate,
		NewSession: func(ctx context.Context, project, dir, model string) (string, string, error) {
			env := acfg.AccountEnv(ctx, chat.LaunchRequest{Provider: "claude"})
			id, err := c.launch(ctx, d.Terminals, project, dir, model, env)
			return id, strings.Join(env, "\n"), err
		},
		Send: func(ctx context.Context, account, id, text string) error {
			var env []string
			if account != "" {
				env = strings.Split(account, "\n")
			}
			_, _, err := sendToCloud(ctx, env, id, text)
			return err
		},
		Finished: func(r cloudrun.Run) { c.report(d.Ctx, r) },
		Changed: func(project string) {
			d.Chat.Bus.Broadcast(chat.Event{"type": "cloud_runs", "project": project})
		},
	}
	if err := os.MkdirAll(c.svc.Dir, 0o700); err != nil {
		slog.Warn("cloud runs are off", "error", err)
		return nil
	}
	h := func(p string, f http.HandlerFunc) { mux.Handle(p, a.RequireUser(f)) }
	h("GET /api/cloudruns", c.get)
	h("GET /api/cloudruns/projects", c.projects)
	h("GET /api/cloudruns/run", c.run)
	h("POST /api/cloudruns/config", c.config)
	h("POST /api/cloudruns/remove", c.remove)
	h("POST /api/cloudruns/repo", c.repo)
	h("POST /api/cloudruns/start", c.start)
	h("POST /api/cloudruns/cancel", c.cancel)
	h("POST /api/cloudruns/renew", c.renew)
	go c.svc.Loop(d.Ctx)
	return c.svc
}

// launch starts a cloud session in a terminal and reads its id from it. The first time Claude
// asks there to trust the folder: the window shows the question, and the user answers.
func (c *cloudRoutes) launch(ctx context.Context, mgr *terminals.Manager, project, dir, model string, env []string) (string, error) {
	t, err := mgr.Start(terminals.Request{Kind: terminals.Claude, Dir: dir, CloudPrompt: cloudrun.FirstPrompt, Model: model, Env: env, Cols: chat.ScreenCols, Rows: chat.ScreenRows})
	if err != nil {
		return "", err
	}
	key := strings.ToLower(filepath.Clean(project))
	tell := func(id string) {
		c.mu.Lock()
		c.opening[key] = id
		delete(c.asks, key)
		delete(c.trouble, key)
		c.mu.Unlock()
		c.svc.Changed(project)
	}
	tell(t.ID)
	defer tell("")
	if c.chat != nil {
		defer c.chat.ForgetQuestions(t.ID)
	}
	limit := time.NewTimer(15 * time.Minute)
	defer limit.Stop()
	for {
		if id := cloudIDRE.Find(t.Hub.Scrollback()); id != nil {
			_ = mgr.Kill(t.ID)
			return string(id), nil
		}
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-limit.C:
			_ = mgr.Kill(t.ID)
			return "", errors.New("the cloud session did not start: Claude waited for an answer in its terminal")
		case <-t.Hub.Done():
			if id := cloudIDRE.Find(t.Hub.Scrollback()); id != nil {
				return string(id), nil
			}
			return "", errors.New("the cloud session did not start: " + lastWords(t.Hub.Scrollback()))
		case <-time.After(500 * time.Millisecond):
		}
		if c.chat == nil {
			continue
		}
		id, p := c.chat.QuestionOn(t)
		c.mu.Lock()
		changed := c.asks[key].ID != id
		if changed {
			c.asks[key] = cloudAsk{ID: id, Prompt: p}
		}
		c.mu.Unlock()
		if changed {
			c.svc.Changed(project)
		}
	}
}

// prepare starts the cloud session of a project just set up.
func (c *cloudRoutes) prepare(dir string) {
	c.svc.Prepare(c.ctx, dir, func(err error) {
		c.mu.Lock()
		c.trouble[strings.ToLower(filepath.Clean(dir))] = err.Error()
		c.mu.Unlock()
		c.svc.Changed(dir)
	})
}

var ansiRE = regexp.MustCompile("\x1b\\][^\x07\x1b]*(?:\x07|\x1b\\\\)|\x1b\\[[0-9;?<>=]*[A-Za-z]|\x1b.")

// lastWords is the end of a terminal's text, without its colours.
func lastWords(b []byte) string {
	s := strings.Join(strings.Fields(ansiRE.ReplaceAllString(string(b), " ")), " ")
	if r := []rune(s); len(r) > 300 {
		s = "…" + string(r[len(r)-300:])
	}
	if s == "" {
		return "Claude ended without a word"
	}
	return s
}

// sendToCloud queues a message in a cloud session (claude -p --cloud).
func sendToCloud(ctx context.Context, env []string, target, text string) (id, url string, err error) {
	claude, err := exec.LookPath("claude")
	if err != nil {
		return "", "", errors.New("Claude Code is not installed")
	}
	ctx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, claude, "-p", text, "--cloud", target, "--output-format", "json")
	cmd.Dir, _ = os.UserHomeDir()
	if len(env) > 0 {
		cmd.Env = append(os.Environ(), env...)
	}
	gitcli.HideWindow(cmd)
	out, _ := cmd.Output()
	var res struct {
		OK        bool   `json:"ok"`
		SessionID string `json:"session_id"`
		URL       string `json:"url"`
		Error     string `json:"error"`
	}
	line := strings.TrimSpace(string(out))
	if i := strings.Index(line, "{"); i >= 0 {
		line = line[i:]
	}
	if json.Unmarshal([]byte(line), &res) != nil {
		return "", "", errCloudSilent
	}
	if !res.OK {
		return "", "", errors.New(res.Error)
	}
	if res.URL == "" && res.SessionID != "" {
		res.URL = "https://claude.ai/code/" + res.SessionID
	}
	return res.SessionID, res.URL, nil
}

var errCloudSilent = errors.New("Claude did not answer: is this computer signed in to claude.ai?")

func gh(ctx context.Context, args ...string) (string, error) {
	path, err := exec.LookPath("gh")
	if err != nil {
		return "", errors.New("the GitHub CLI (gh) is needed: install it and sign in with gh auth login")
	}
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, path, args...)
	cmd.Dir = os.TempDir()
	cmd.Env = append(os.Environ(), "GH_PROMPT_DISABLED=1", "NO_COLOR=1")
	gitcli.HideWindow(cmd)
	out, err := cmd.Output()
	if err != nil {
		var x *exec.ExitError
		if errors.As(err, &x) && len(x.Stderr) > 0 {
			return "", fmt.Errorf("GitHub: %s", strings.TrimSpace(string(x.Stderr)))
		}
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}

func repoIsPrivate(ctx context.Context, repo string) (bool, error) {
	v, err := gh(ctx, "repo", "view", strings.TrimPrefix(repo, "https://github.com/"), "--json", "visibility", "--jq", ".visibility")
	return err == nil && v != "PUBLIC" && v != "", err
}

// report hands a result to the session that asked for it.
func (c *cloudRoutes) report(ctx context.Context, r cloudrun.Run) {
	if r.Session == "" {
		return
	}
	args, _ := json.Marshal(map[string]any{"provider": r.Provider, "sessionId": r.Session, "message": cloudrun.Report(r)})
	if _, e := c.mcp.openSession(ctx, mcpCaller{label: "GodCLI's cloud runs"}, args); e != nil {
		slog.Warn("cloud run result not delivered", "id", r.ID, "error", e.error)
	}
}

// configOf is the setup for a folder: its own, its repository's, or the one a worktree belongs to.
func (c *cloudRoutes) configOf(ctx context.Context, dir string) (cloudrun.Project, bool) {
	return cloudConfigOf(ctx, c.svc, dir)
}

func cloudConfigOf(ctx context.Context, svc *cloudrun.Service, dir string) (cloudrun.Project, bool) {
	for d := filepath.Clean(dir); ; {
		if p, ok := svc.Config(ctx, d); ok {
			return p, true
		}
		if main := sidebar.MainRepo(d); main != "" {
			if p, ok := svc.Config(ctx, main); ok {
				return p, true
			}
		}
		up := filepath.Dir(d)
		if up == d {
			return cloudrun.Project{}, false
		}
		d = up
	}
}

func (c *cloudRoutes) folder(w http.ResponseWriter, r *http.Request, p string) (string, bool) {
	dir, e := c.mcp.projectFolder(r.Context(), p)
	if e != nil {
		writeCoded(w, e.status, e.code, e.error)
		return "", false
	}
	return dir, true
}

// proposed reads <project>/.godcli/cloud.json, a setup to show the user: nothing of it counts until they save it.
func proposed(dir string) *cloudrun.Project {
	f := filepath.Join(dir, ".godcli", "cloud.json")
	info, err := os.Stat(f)
	if err != nil || info.Size() > 64<<10 {
		return nil
	}
	b, err := os.ReadFile(f)
	var p cloudrun.Project
	if err != nil || json.Unmarshal(b, &p) != nil {
		return nil
	}
	return &cloudrun.Project{Repo: p.Repo, Files: p.Files, Setup: p.Setup, Model: p.Model}
}

func (c *cloudRoutes) get(w http.ResponseWriter, r *http.Request) {
	dir, ok := c.folder(w, r, r.URL.Query().Get("project"))
	if !ok {
		return
	}
	out := map[string]any{"configured": false, "runs": []cloudrun.Run{}}
	if p, ok := c.svc.Config(r.Context(), dir); ok {
		runs, err := c.svc.Runs(r.Context(), dir, 50)
		if err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		c.mu.Lock()
		key := strings.ToLower(filepath.Clean(dir))
		term, ask, trouble := c.opening[key], c.asks[key], c.trouble[key]
		c.mu.Unlock()
		out = map[string]any{"configured": true, "config": p, "runs": runs, "terminalId": term, "trouble": trouble}
		if ask.ID != "" {
			out["question"] = ask
		}
	} else if p := proposed(dir); p != nil {
		out["proposal"] = p
	}
	writeJSON(w, http.StatusOK, out)
}

func (c *cloudRoutes) projects(w http.ResponseWriter, r *http.Request) {
	list, err := c.svc.Projects(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (c *cloudRoutes) run(w http.ResponseWriter, r *http.Request) {
	x, ok := c.svc.Get(r.Context(), r.URL.Query().Get("id"))
	if !ok {
		writeError(w, http.StatusNotFound, "no such run")
		return
	}
	writeJSON(w, http.StatusOK, x)
}

func (c *cloudRoutes) config(w http.ResponseWriter, r *http.Request) {
	var p cloudrun.Project
	if !readJSON(w, r, &p, 64<<10) {
		return
	}
	dir, ok := c.folder(w, r, p.Path)
	if !ok {
		return
	}
	p.Path = dir
	if !validModel(p.Model) {
		writeError(w, http.StatusBadRequest, "invalid model")
		return
	}
	if err := c.svc.Configure(r.Context(), p); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	c.prepare(dir)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

type cloudBody struct {
	Project string `json:"project"`
	Command string `json:"command"`
	Minutes int    `json:"minutes"`
	ID      string `json:"id"`
	Name    string `json:"name"`
}

func (c *cloudRoutes) remove(w http.ResponseWriter, r *http.Request) {
	c.change(w, r, func(ctx context.Context, b cloudBody) (any, error) { return true, c.svc.Remove(ctx, b.Project) })
}

func (c *cloudRoutes) renew(w http.ResponseWriter, r *http.Request) {
	c.change(w, r, func(ctx context.Context, b cloudBody) (any, error) { return true, c.svc.ForgetSession(ctx, b.Project) })
}

func (c *cloudRoutes) cancel(w http.ResponseWriter, r *http.Request) {
	c.change(w, r, func(ctx context.Context, b cloudBody) (any, error) { return true, c.svc.Cancel(ctx, b.ID) })
}

func (c *cloudRoutes) start(w http.ResponseWriter, r *http.Request) {
	c.change(w, r, func(ctx context.Context, b cloudBody) (any, error) {
		return c.svc.Add(ctx, cloudrun.Run{Project: b.Project, Command: b.Command, Minutes: b.Minutes})
	})
}

var repoNameRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,99}$`)

// repo creates an empty private repository on the user's GitHub.
func (c *cloudRoutes) repo(w http.ResponseWriter, r *http.Request) {
	c.change(w, r, func(ctx context.Context, b cloudBody) (any, error) {
		if !repoNameRE.MatchString(b.Name) {
			return nil, errors.New("invalid repository name")
		}
		return gh(ctx, "repo", "create", b.Name, "--private")
	})
}

func (c *cloudRoutes) change(w http.ResponseWriter, r *http.Request, f func(context.Context, cloudBody) (any, error)) {
	var b cloudBody
	if !readJSON(w, r, &b, 64<<10) {
		return
	}
	out, err := f(r.Context(), b)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "result": out})
}

// cloudRun is the tool cloud_run: it queues a command and answers at once.
func (m *mcpRoutes) cloudRun(ctx context.Context, c mcpCaller, args json.RawMessage) (any, *mcpError) {
	var a struct {
		Command string   `json:"command"`
		Files   []string `json:"files"`
		Overlay []string `json:"overlay"`
		Minutes int      `json:"minutes"`
		Report  *bool    `json:"report"`
	}
	if e := decodeArgs(args, &a); e != nil {
		return nil, e
	}
	p, dir, e := m.cloudProject(ctx, c)
	if e != nil {
		return nil, e
	}
	r := cloudrun.Run{Project: p.Path, Dir: dir, Command: a.Command, Changed: a.Files, Overlays: a.Overlay, Minutes: a.Minutes}
	if c.known && (a.Report == nil || *a.Report) {
		r.Provider, r.Session = c.provider, c.sessionID
	}
	r, err := m.cloud.Add(ctx, r)
	if err != nil {
		return nil, mcpErr(http.StatusBadRequest, "CLOUD_RUN", err.Error())
	}
	return map[string]any{"id": r.ID, "state": r.State, "commit": r.Commit,
		"note": "Queued. The result comes to this session as a message when it ends: do not wait or poll for it."}, nil
}

// cloudRuns is the tool cloud_runs: the project's runs, or one with its output.
func (m *mcpRoutes) cloudRuns(ctx context.Context, c mcpCaller, args json.RawMessage) (any, *mcpError) {
	var a struct {
		ID     string `json:"id"`
		Cancel bool   `json:"cancel"`
	}
	if e := decodeArgs(args, &a); e != nil {
		return nil, e
	}
	p, _, e := m.cloudProject(ctx, c)
	if e != nil {
		return nil, e
	}
	if a.ID == "" {
		runs, err := m.cloud.Runs(ctx, p.Path, 20)
		if err != nil {
			return nil, internalError()
		}
		return map[string]any{"runs": runs, "files": p.Files}, nil
	}
	r, ok := m.cloud.Get(ctx, a.ID)
	if !ok || !sameFolder(r.Project, p.Path) {
		return nil, mcpErr(http.StatusNotFound, "RUN_NOT_FOUND", "no such run in this project")
	}
	if a.Cancel {
		if c.known && r.Session != "" && !c.is(r.Provider, r.Session) {
			return nil, mcpErr(http.StatusConflict, "NOT_YOURS", "another session asked for this run")
		}
		if err := m.cloud.Cancel(ctx, r.ID); err != nil {
			return nil, mcpErr(http.StatusBadGateway, "CLOUD_RUN", err.Error())
		}
		r, _ = m.cloud.Get(ctx, a.ID)
	}
	return r, nil
}

func (m *mcpRoutes) cloudProject(ctx context.Context, c mcpCaller) (cloudrun.Project, string, *mcpError) {
	dir := m.termDir(c.terminalID)
	if m.cloud == nil || dir == "" {
		return cloudrun.Project{}, "", mcpErr(http.StatusConflict, "CLOUD_RUN", "cloud runs are not available here")
	}
	p, ok := cloudConfigOf(ctx, m.cloud, dir)
	if !ok {
		return p, "", mcpErr(http.StatusConflict, "CLOUD_NOT_SET_UP", cloudrun.ErrNotConfigured.Error())
	}
	return p, dir, nil
}
