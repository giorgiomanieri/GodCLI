package server

import (
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/giorgiomanieri/godcli/internal/agentcfg"
	"github.com/giorgiomanieri/godcli/internal/catalog"
	"github.com/giorgiomanieri/godcli/internal/chat"
	"github.com/giorgiomanieri/godcli/internal/terminals"
)

// registerAgentConfig registers the routes of the agents block (docs/AGENTS.md):
// accounts, permissions, MCP servers, skills, mods and GodCLI's hooks under
// /api/agents (refused through the tunnel by the gate), and Claude's Code
// Mode under /api/codemode (GodCLI's own choice, so a phone may change it).
func registerAgentConfig(mux *http.ServeMux, a *authRoutes, d Deps) {
	if d.DataDir == "" {
		return
	}
	svc := agentcfg.New(d.DB, d.DataDir)
	svc.HookSettings = filepath.Join(d.DataDir, "claude-hooks-settings.json")
	registerAgentConfigWith(mux, a, d, svc)
}

// registerAgentConfigWith wires a ready service (tests pass one over temporary folders).
func registerAgentConfigWith(mux *http.ServeMux, a *authRoutes, d Deps, svc *agentcfg.Service) {
	if d.Catalog != nil {
		svc.ProjectKnown = d.Catalog.KnownFolder
		d.Catalog.SetExtraRoots(svc.ExtraRoots)
	}
	if d.Chat != nil {
		d.Chat.SetLauncher(svc)
		svc.InUse = func(provider, dir string) bool {
			for _, x := range d.Chat.RunningDirs(provider) {
				if x != "" && strings.EqualFold(filepath.Clean(x), filepath.Clean(dir)) {
					return true
				}
			}
			return false
		}
	}
	registerShare(mux, a, d, svc)
	r := &agentCfgRoutes{svc: svc, chat: d.Chat, terms: d.Terminals, cat: d.Catalog}
	h := func(f http.HandlerFunc) http.Handler { return a.RequireUser(f) }
	mux.Handle("GET /api/context", h(r.folderContext))
	mux.Handle("PUT /api/context", h(r.saveContext))
	mux.Handle("POST /api/context/memory", h(r.addMemoryNote))
	mux.Handle("POST /api/context/attach", h(r.attachContext))
	mux.Handle("DELETE /api/context", h(r.deleteContext))
	mux.Handle("GET /api/import/claude", h(r.claudeImportSources))
	mux.Handle("POST /api/import/claude", h(r.claudeImport))
	mux.Handle("GET /api/agents/{provider}/accounts", h(r.accounts))
	mux.Handle("POST /api/agents/{provider}/accounts", h(r.addAccount))
	mux.Handle("POST /api/agents/{provider}/accounts/{name}/login", h(r.login))
	mux.Handle("PUT /api/agents/{provider}/accounts/active", h(r.setActive))
	mux.Handle("DELETE /api/agents/{provider}/accounts/{name}", h(r.removeAccount))
	mux.Handle("GET /api/agents/{provider}/sessions/{id}/account", h(r.sessionAccount))
	mux.Handle("PUT /api/agents/{provider}/sessions/{id}/account", h(r.moveSession))
	mux.Handle("GET /api/agents/{provider}/permissions", h(r.permissions))
	mux.Handle("PUT /api/agents/{provider}/permissions", h(r.setPermissions))
	mux.Handle("GET /api/agents/{provider}/mcp", h(r.mcp))
	mux.Handle("POST /api/agents/{provider}/mcp", h(r.addMCP))
	mux.Handle("DELETE /api/agents/{provider}/mcp/{scope}/{name}", h(r.removeMCP))
	mux.Handle("PATCH /api/agents/{provider}/mcp/{name}", h(r.toggleMCP))
	mux.Handle("GET /api/agents/{provider}/skills", h(r.skills))
	mux.Handle("GET /api/agents/{provider}/skills/{scope}/{name}", h(r.skill))
	mux.Handle("PUT /api/agents/{provider}/skills/{scope}/{name}", h(r.saveSkill))
	mux.Handle("DELETE /api/agents/{provider}/skills/{scope}/{name}", h(r.deleteSkill))
	mux.Handle("POST /api/agents/claude/skills/creator", h(r.skillCreator))
	mux.Handle("POST /api/agents/{provider}/skills/install", h(r.installSkill))
	mux.Handle("GET /api/agents/{provider}/mods", h(r.mods))
	mux.Handle("PUT /api/agents/{provider}/mods/{id}", h(r.setMod))
	mux.Handle("GET /api/agents/{provider}/hooks", h(r.hooks))
	mux.Handle("GET /api/codemode", h(r.codeMode))
	mux.Handle("PUT /api/codemode", h(r.setCodeMode))
	mux.Handle("POST /api/codemode/git", h(r.installGit))
}

type agentCfgRoutes struct {
	svc   *agentcfg.Service
	chat  *chat.Service
	terms *terminals.Manager
	cat   *catalog.Catalog
}

// fail answers a service's refusal with its code, anything else as a 500.
func (r *agentCfgRoutes) fail(w http.ResponseWriter, err error) {
	var e *agentcfg.Error
	if errors.As(err, &e) {
		writeCoded(w, e.Status, e.Code, e.Message)
		return
	}
	writeCoded(w, http.StatusInternalServerError, "AGENTCFG_FAILED", err.Error())
}

// provider reads {provider}; false (and a 404) for anything but claude or codex.
func agentcfgProvider(w http.ResponseWriter, req *http.Request) (string, bool) {
	p := req.PathValue("provider")
	if p != "claude" && p != "codex" {
		writeCoded(w, http.StatusNotFound, "NOT_FOUND", "unknown agent")
		return "", false
	}
	return p, true
}

func agentcfgClaudeOnly(w http.ResponseWriter, req *http.Request) bool {
	p, ok := agentcfgProvider(w, req)
	if ok && p != "claude" {
		writeCoded(w, http.StatusNotFound, "NOT_FOUND", "only Claude has this")
		return false
	}
	return ok
}

// Accounts.

func (r *agentCfgRoutes) accounts(w http.ResponseWriter, req *http.Request) {
	p, ok := agentcfgProvider(w, req)
	if !ok {
		return
	}
	list, err := r.svc.Accounts(req.Context(), p)
	if err != nil {
		r.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"accounts": list, "active": r.svc.Active(req.Context(), p).Name})
}

// startLogin opens the CLI of an account in a terminal: a CLI without a login
// asks for one there, and the user answers in the terminal.
func (r *agentCfgRoutes) startLogin(p string, acc agentcfg.Account) (string, error) {
	if r.terms == nil {
		return "", errors.New("terminals are not available")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	t, err := r.terms.Start(terminals.Request{Kind: terminals.Kind(p), Dir: home, Env: agentcfg.EnvFor(acc), Cols: 120, Rows: 30})
	if err != nil {
		return "", err
	}
	return t.ID, nil
}

func (r *agentCfgRoutes) addAccount(w http.ResponseWriter, req *http.Request) {
	p, ok := agentcfgProvider(w, req)
	if !ok {
		return
	}
	var body struct {
		Name  string `json:"name"`
		Login *bool  `json:"login"`
	}
	if !readJSON(w, req, &body, 4<<10) {
		return
	}
	acc, err := r.svc.AddAccount(p, strings.TrimSpace(body.Name))
	if err != nil {
		r.fail(w, err)
		return
	}
	out := map[string]any{"account": acc}
	if body.Login == nil || *body.Login {
		id, err := r.startLogin(p, acc)
		if err != nil {
			writeCoded(w, http.StatusBadRequest, "LOGIN_NOT_STARTED", err.Error())
			return
		}
		out["terminalId"] = id
	}
	writeJSON(w, http.StatusOK, out)
}

func (r *agentCfgRoutes) login(w http.ResponseWriter, req *http.Request) {
	p, ok := agentcfgProvider(w, req)
	if !ok {
		return
	}
	list, err := r.svc.Accounts(req.Context(), p)
	if err != nil {
		r.fail(w, err)
		return
	}
	for _, acc := range list {
		if acc.Name == req.PathValue("name") {
			id, err := r.startLogin(p, acc)
			if err != nil {
				writeCoded(w, http.StatusBadRequest, "LOGIN_NOT_STARTED", err.Error())
				return
			}
			writeJSON(w, http.StatusOK, map[string]string{"terminalId": id})
			return
		}
	}
	writeCoded(w, http.StatusNotFound, "NOT_FOUND", "account not found")
}

func (r *agentCfgRoutes) setActive(w http.ResponseWriter, req *http.Request) {
	p, ok := agentcfgProvider(w, req)
	if !ok {
		return
	}
	var body struct {
		Name string `json:"name"`
	}
	if !readJSON(w, req, &body, 4<<10) {
		return
	}
	if err := r.svc.SetActive(req.Context(), p, body.Name); err != nil {
		r.fail(w, err)
		return
	}
	r.accounts(w, req)
}

func (r *agentCfgRoutes) removeAccount(w http.ResponseWriter, req *http.Request) {
	p, ok := agentcfgProvider(w, req)
	if !ok {
		return
	}
	if err := r.svc.RemoveAccount(req.Context(), p, req.PathValue("name")); err != nil {
		r.fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// Permissions.

func (r *agentCfgRoutes) permissions(w http.ResponseWriter, req *http.Request) {
	p, ok := agentcfgProvider(w, req)
	if !ok {
		return
	}
	out, err := r.svc.Permissions(req.Context(), p, req.URL.Query().Get("project"))
	if err != nil {
		r.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (r *agentCfgRoutes) setPermissions(w http.ResponseWriter, req *http.Request) {
	p, ok := agentcfgProvider(w, req)
	if !ok {
		return
	}
	if p == "codex" {
		var body struct {
			ApprovalPolicy string `json:"approvalPolicy"`
			SandboxMode    string `json:"sandboxMode"`
		}
		if !readJSON(w, req, &body, 4<<10) {
			return
		}
		pol, err := r.svc.SetCodexPolicy(req.Context(), body.ApprovalPolicy, body.SandboxMode)
		if err != nil {
			r.fail(w, err)
			return
		}
		writeJSON(w, http.StatusOK, pol)
		return
	}
	var body agentcfg.ClaudeRulesInput
	if !readJSON(w, req, &body, 1<<20) {
		return
	}
	rules, err := r.svc.SetClaudeRules(req.Context(), body)
	if err != nil {
		r.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, rules)
}

// MCP servers.

func (r *agentCfgRoutes) mcp(w http.ResponseWriter, req *http.Request) {
	p, ok := agentcfgProvider(w, req)
	if !ok {
		return
	}
	out, err := r.svc.MCP(req.Context(), p, req.URL.Query().Get("project"))
	if err != nil {
		r.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (r *agentCfgRoutes) addMCP(w http.ResponseWriter, req *http.Request) {
	p, ok := agentcfgProvider(w, req)
	if !ok {
		return
	}
	var body agentcfg.MCPInput
	if !readJSON(w, req, &body, 256<<10) {
		return
	}
	if err := r.svc.AddMCP(req.Context(), p, body); err != nil {
		r.fail(w, err)
		return
	}
	out, err := r.svc.MCP(req.Context(), p, body.Project)
	if err != nil {
		r.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (r *agentCfgRoutes) removeMCP(w http.ResponseWriter, req *http.Request) {
	p, ok := agentcfgProvider(w, req)
	if !ok {
		return
	}
	project := req.URL.Query().Get("project")
	if err := r.svc.RemoveMCP(req.Context(), p, req.PathValue("scope"), project, req.PathValue("name")); err != nil {
		r.fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (r *agentCfgRoutes) toggleMCP(w http.ResponseWriter, req *http.Request) {
	p, ok := agentcfgProvider(w, req)
	if !ok {
		return
	}
	var body struct {
		Enabled bool `json:"enabled"`
	}
	if !readJSON(w, req, &body, 4<<10) {
		return
	}
	if err := r.svc.SetMCPEnabled(req.Context(), p, req.PathValue("name"), body.Enabled); err != nil {
		r.fail(w, err)
		return
	}
	out, err := r.svc.MCP(req.Context(), p, "")
	if err != nil {
		r.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// Skills.

func (r *agentCfgRoutes) skills(w http.ResponseWriter, req *http.Request) {
	p, ok := agentcfgProvider(w, req)
	if !ok {
		return
	}
	list, err := r.svc.Skills(req.Context(), p, req.URL.Query().Get("project"))
	if err != nil {
		r.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"skills": list, "trash": agentcfg.TrashName})
}

func (r *agentCfgRoutes) skill(w http.ResponseWriter, req *http.Request) {
	p, ok := agentcfgProvider(w, req)
	if !ok {
		return
	}
	q := req.URL.Query()
	sk, content, err := r.svc.SkillContent(req.Context(), p, req.PathValue("scope"), q.Get("plugin"), req.PathValue("name"), q.Get("project"))
	if err != nil {
		r.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"skill": sk, "content": content})
}

func (r *agentCfgRoutes) deleteSkill(w http.ResponseWriter, req *http.Request) {
	p, ok := agentcfgProvider(w, req)
	if !ok {
		return
	}
	if err := r.svc.DeleteSkill(req.Context(), p, req.PathValue("scope"), req.PathValue("name"), req.URL.Query().Get("project")); err != nil {
		r.fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (r *agentCfgRoutes) saveSkill(w http.ResponseWriter, req *http.Request) {
	p, ok := agentcfgProvider(w, req)
	if !ok {
		return
	}
	var body struct {
		Content string `json:"content"`
		Project string `json:"project"`
	}
	if !readJSON(w, req, &body, 2<<20) {
		return
	}
	if err := r.svc.SaveSkill(req.Context(), p, req.PathValue("scope"), req.PathValue("name"), body.Project, body.Content); err != nil {
		r.fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// skillCreator gives the folder the chat that creates skills runs in.
func (r *agentCfgRoutes) skillCreator(w http.ResponseWriter, req *http.Request) {
	var body struct {
		Project string `json:"project"`
	}
	if !readJSON(w, req, &body, 8<<10) {
		return
	}
	cwd, err := r.svc.Creator(req.Context(), r.svc.Dirs.DataDir, body.Project)
	if err != nil {
		r.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"cwd": cwd})
}

// installSkill takes JSON {scope, project, folder} for a folder on this
// computer, or a multipart form with "file" (a .zip), "scope" and "project".
func (r *agentCfgRoutes) installSkill(w http.ResponseWriter, req *http.Request) {
	p, ok := agentcfgProvider(w, req)
	if !ok {
		return
	}
	if strings.HasPrefix(req.Header.Get("Content-Type"), "multipart/form-data") {
		req.Body = http.MaxBytesReader(w, req.Body, agentcfg.MaxSkillZip+1<<20)
		mr, err := req.MultipartReader()
		if err != nil {
			writeCoded(w, http.StatusBadRequest, "INVALID", "invalid form")
			return
		}
		var scope, project, name, tmp string
		defer func() {
			if tmp != "" {
				os.Remove(tmp)
			}
		}()
		for {
			part, err := mr.NextPart()
			if err == io.EOF {
				break
			}
			if err != nil {
				writeCoded(w, http.StatusRequestEntityTooLarge, "SKILL_TOO_LARGE", "the archive is too large")
				return
			}
			switch part.FormName() {
			case "scope", "project":
				v, _ := io.ReadAll(io.LimitReader(part, 2048))
				if part.FormName() == "scope" {
					scope = string(v)
				} else {
					project = string(v)
				}
			case "file":
				if tmp != "" {
					continue
				}
				name = filepath.Base(part.FileName())
				f, err := os.CreateTemp("", "godcli-skill-*.zip")
				if err != nil {
					r.fail(w, err)
					return
				}
				tmp = f.Name()
				n, err := io.Copy(f, io.LimitReader(part, agentcfg.MaxSkillZip+1))
				f.Close()
				if err != nil || n > agentcfg.MaxSkillZip {
					writeCoded(w, http.StatusRequestEntityTooLarge, "SKILL_TOO_LARGE", "the archive is too large")
					return
				}
			}
			part.Close()
		}
		if tmp == "" {
			writeCoded(w, http.StatusBadRequest, "INVALID", "a .zip file is needed")
			return
		}
		sk, err := r.svc.InstallSkillZip(req.Context(), p, scope, project, tmp, name)
		if err != nil {
			r.fail(w, err)
			return
		}
		writeJSON(w, http.StatusOK, sk)
		return
	}
	var body struct {
		Scope   string `json:"scope"`
		Project string `json:"project"`
		Folder  string `json:"folder"`
	}
	if !readJSON(w, req, &body, 8<<10) {
		return
	}
	sk, err := r.svc.InstallSkillFolder(req.Context(), p, body.Scope, body.Project, body.Folder)
	if err != nil {
		r.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, sk)
}

// Mods and hooks (Claude only).

func (r *agentCfgRoutes) mods(w http.ResponseWriter, req *http.Request) {
	if !agentcfgClaudeOnly(w, req) {
		return
	}
	list, err := r.svc.Mods(req.Context())
	if err != nil {
		r.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"mods": list})
}

func (r *agentCfgRoutes) setMod(w http.ResponseWriter, req *http.Request) {
	if !agentcfgClaudeOnly(w, req) {
		return
	}
	var body struct {
		Enabled bool `json:"enabled"`
	}
	if !readJSON(w, req, &body, 4<<10) {
		return
	}
	list, err := r.svc.SetModEnabled(req.Context(), req.PathValue("id"), body.Enabled)
	if err != nil {
		r.fail(w, err)
		return
	}
	// Claude reads its plugins when it starts: idle sessions start again at the next message.
	waiting := 0
	if r.chat != nil {
		waiting = r.chat.RestartAll("claude")
	}
	writeJSON(w, http.StatusOK, map[string]any{"mods": list, "waiting": waiting})
}

func (r *agentCfgRoutes) hooks(w http.ResponseWriter, req *http.Request) {
	if !agentcfgClaudeOnly(w, req) {
		return
	}
	writeJSON(w, http.StatusOK, r.svc.Hooks())
}

// Code Mode.

func (r *agentCfgRoutes) codeMode(w http.ResponseWriter, req *http.Request) {
	cm, err := r.svc.CodeMode(req.Context(), req.URL.Query().Get("sessionId"))
	if err != nil {
		r.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, cm)
}

// installGit installs Git for Windows, which Code Mode needs there, in a terminal.
func (r *agentCfgRoutes) installGit(w http.ResponseWriter, req *http.Request) {
	if r.terms == nil {
		writeError(w, http.StatusServiceUnavailable, "terminals are not available")
		return
	}
	home, _ := os.UserHomeDir()
	t, err := r.terms.Start(terminals.Request{Kind: terminals.Shell, Dir: home, Install: "git", Cols: 120, Rows: 30})
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"terminalId": t.ID})
}

func (r *agentCfgRoutes) setCodeMode(w http.ResponseWriter, req *http.Request) {
	var body struct {
		Enabled   *bool  `json:"enabled"`
		SessionID string `json:"sessionId"`
	}
	if !readJSON(w, req, &body, 4<<10) {
		return
	}
	if body.Enabled == nil {
		writeCoded(w, http.StatusBadRequest, "INVALID_CODE_MODE", "enabled must be true or false")
		return
	}
	cm, err := r.svc.SetCodeMode(req.Context(), body.SessionID, *body.Enabled)
	if err != nil {
		r.fail(w, err)
		return
	}
	// Claude reads the mode when it starts: the idle terminal closes, and the
	// next message resumes the session with the new mode.
	waiting := false
	if body.SessionID != "" && r.chat != nil {
		waiting = r.chat.Restart("claude", body.SessionID)
	}
	writeJSON(w, http.StatusOK, map[string]any{"codeMode": cm, "waiting": waiting})
}

// sessionTranscript is the transcript of the session a request names, or an answer already written.
func (r *agentCfgRoutes) sessionTranscript(w http.ResponseWriter, req *http.Request) (string, string, bool) {
	p, ok := agentcfgProvider(w, req)
	if !ok {
		return "", "", false
	}
	path := ""
	if r.cat != nil {
		path = r.cat.Path(req.Context(), p, req.PathValue("id"))
	}
	if path == "" {
		writeCoded(w, http.StatusNotFound, "NOT_FOUND", "session not found")
		return "", "", false
	}
	return p, path, true
}

// sessionAccount answers which account a session resumes with: the one whose folder holds it.
func (r *agentCfgRoutes) sessionAccount(w http.ResponseWriter, req *http.Request) {
	p, path, ok := r.sessionTranscript(w, req)
	if !ok {
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"account": r.svc.ProfileOf(p, path).Name})
}

// moveSession moves a session to another account: its CLI is stopped, its
// files go to that account's folder, and the next message resumes it there.
func (r *agentCfgRoutes) moveSession(w http.ResponseWriter, req *http.Request) {
	p, path, ok := r.sessionTranscript(w, req)
	if !ok {
		return
	}
	var body struct {
		Name string `json:"name"`
	}
	if !readJSON(w, req, &body, 4<<10) {
		return
	}
	if r.svc.ProfileOf(p, path).Name == body.Name {
		writeJSON(w, http.StatusOK, map[string]any{"account": body.Name, "moved": false})
		return
	}
	if r.chat != nil && !r.chat.Stop(p, req.PathValue("id")) {
		writeCoded(w, http.StatusConflict, "SESSION_BUSY", "the agent is working: wait for the end of the turn")
		return
	}
	if _, err := r.svc.MoveSession(req.Context(), p, path, body.Name); err != nil {
		r.fail(w, err)
		return
	}
	if r.cat != nil {
		_, _ = r.cat.Scan(req.Context())
	}
	writeJSON(w, http.StatusOK, map[string]any{"account": body.Name, "moved": true})
}
