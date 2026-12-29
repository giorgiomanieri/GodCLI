// Package terminals keeps the terminals GodCLI started, one per key, shared by every viewer.
package terminals

import (
	"path/filepath"
	"encoding/json"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/giorgiomanieri/godcli/internal/pty"
)

// Kind is what a terminal runs. Only these can be started: the API never runs
// a command line it was sent.
type Kind string

const (
	// Claude runs the interactive Claude Code CLI.
	Claude Kind = "claude"
	// Codex runs the interactive Codex CLI.
	Codex Kind = "codex"
	// Shell runs the user's shell (PowerShell on Windows).
	Shell Kind = "shell"
)

// ErrNotFound is returned for a terminal id that does not exist (or has exited and been reaped).
var ErrNotFound = errors.New("terminal not found")

// Request is what a new terminal runs and where.
type Request struct {
	// ID is the terminal's id; one is made up when empty. Letters and digits only.
	ID   string
	Kind Kind
	Dir  string
	// Resume is a provider session id to continue (claude --resume / codex resume).
	Resume string
	// NewSessionID starts Claude on this id (claude --session-id), so its transcript is known at once.
	NewSessionID string
	// Name is the display name of a new Claude session (claude --name): what other sessions see in ListAgents.
	Name string	// Settings is a settings file for this launch only (claude --settings): GodCLI's hooks.
	Settings string
	// Model and Effort choose the model of a Claude or Codex start.
	Model, Effort string
	// PermissionMode is the permission mode of a Claude or Codex start ("" =
	// the CLI's own settings): claude --permission-mode; Codex maps it to its
	// sandbox and approval policy (see codexModeArgs).
	PermissionMode string
	// Install installs a tool instead of starting a program: "git" (Git for Windows, from winget).
	Install string
	// Teleport brings a Claude Code cloud session to this computer (claude --teleport):
	// an id or a claude.ai/code link; TeleportPick lets the user choose it from the list.
	Teleport     string
	TeleportPick bool
	// CloudPrompt starts a new cloud session on Dir's repository (claude --cloud), one line.
	CloudPrompt string
	// Update runs the CLI's own updater ("claude update", "codex update") instead of a
	// session, or installs the CLI with npm when it is not there yet.
	Update bool
	// MCPConfig is a file passed to claude --mcp-config; CodexConfig are "key=value"
	// overrides passed to codex as -c. Both are set by GodCLI, never by the API.
	MCPConfig string
	// SystemPromptFile is added to Claude's system prompt (claude --append-system-prompt-file).
	SystemPromptFile string
	CodexConfig      []string
	// CodexInstructions are Codex's developer_instructions for this start.
	CodexInstructions string
	// Env is added to the program's environment.
	Env        []string
	Cols, Rows uint16
}

// Terminal is one running program and the hub its viewers subscribe to.
type Terminal struct {
	ID      string
	Kind    Kind
	Dir     string
	Started time.Time
	term    *pty.Terminal
	Hub     *pty.Hub

	mu       sync.Mutex
	exited   bool
	exitCode int
}

// Write sends input to the program.
func (t *Terminal) Write(p []byte) (int, error) { return t.term.Write(p) }

// Resize changes the terminal size.
func (t *Terminal) Resize(cols, rows uint16) error { return t.term.Resize(cols, rows) }

// Exited reports whether the program ended, and its exit code.
func (t *Terminal) Exited() (bool, int) {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.exited, t.exitCode
}

// Manager starts and finds terminals.
type Manager struct {
	mu    sync.Mutex
	terms map[string]*Terminal
	// Max is how many terminals may run at once.
	Max int
	// lookPath resolves a program name; replaced in tests.
	lookPath func(string) (string, error)
}

// NewManager returns an empty Manager allowing up to 32 terminals.
func NewManager() *Manager {
	return &Manager{terms: map[string]*Terminal{}, Max: 32, lookPath: exec.LookPath}
}

// Start runs a new terminal.
func (m *Manager) Start(req Request) (*Terminal, error) {
	if req.ID != "" && !validSessionID(req.ID) {
		return nil, fmt.Errorf("invalid terminal id")
	}
	info, err := os.Stat(req.Dir)
	if err != nil || !info.IsDir() {
		return nil, fmt.Errorf("%q is not a folder", req.Dir)
	}
	command, args, err := m.commandFor(req)
	if err != nil {
		return nil, err
	}
	m.mu.Lock()
	if len(m.terms) >= m.Max {
		m.mu.Unlock()
		return nil, fmt.Errorf("too many terminals open (%d)", m.Max)
	}
	m.mu.Unlock()

	var env []string
	if len(req.Env) > 0 {
		env = mergeEnv(os.Environ(), req.Env)
	}
	term, err := pty.Start(pty.Options{Command: command, Args: args, Dir: req.Dir, Env: env, Cols: req.Cols, Rows: req.Rows})
	if err != nil {
		return nil, err
	}
	id := req.ID
	if id == "" {
		id = newID()
	}
	t := &Terminal{ID: id, Kind: req.Kind, Dir: req.Dir, Started: time.Now(), term: term, Hub: pty.NewHub(term, pty.HubOptions{})}
	m.mu.Lock()
	m.terms[t.ID] = t
	m.mu.Unlock()
	go func() {
		code, _ := term.Wait()
		t.mu.Lock()
		t.exited, t.exitCode = true, code
		t.mu.Unlock()
		<-t.Hub.Done()
		// Kept a minute so a viewer can still read how it ended.
		time.AfterFunc(time.Minute, func() { m.remove(t.ID) })
	}()
	return t, nil
}

// Get returns a terminal by id.
func (m *Manager) Get(id string) (*Terminal, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	t, ok := m.terms[id]
	if !ok {
		return nil, ErrNotFound
	}
	return t, nil
}

// List returns the terminals, in no particular order.
func (m *Manager) List() []*Terminal {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]*Terminal, 0, len(m.terms))
	for _, t := range m.terms {
		out = append(out, t)
	}
	return out
}

// Kill ends a terminal's program.
func (m *Manager) Kill(id string) error {
	t, err := m.Get(id)
	if err != nil {
		return err
	}
	return t.term.Kill()
}

// CloseAll ends every terminal; used at shutdown.
func (m *Manager) CloseAll() {
	for _, t := range m.List() {
		_ = t.term.Close()
	}
}

func (m *Manager) remove(id string) {
	m.mu.Lock()
	t := m.terms[id]
	delete(m.terms, id)
	m.mu.Unlock()
	if t != nil {
		_ = t.term.Close()
	}
}

func (m *Manager) commandFor(req Request) (string, []string, error) {
	if (req.Resume != "" && !validSessionID(req.Resume)) || (req.NewSessionID != "" && !validSessionID(req.NewSessionID)) {
		return "", nil, fmt.Errorf("invalid session id")
	}
	if !validOption(req.Model) || !validOption(req.Effort) {
		return "", nil, fmt.Errorf("invalid model or effort")
	}
	if !validMode(req.Kind, req.PermissionMode) {
		return "", nil, fmt.Errorf("invalid permission mode")
	}
	if req.Install != "" {
		return m.installTool(req.Install)
	}
	switch req.Kind {
	case Claude:
		path, err := m.lookPath("claude")
		if err != nil && req.Update {
			return m.claudeInstall()
		}
		if err != nil {
			return "", nil, fmt.Errorf("Claude Code is not installed or not on the PATH")
		}
		if req.Update {
			return path, []string{"update"}, nil
		}
		if req.TeleportPick {
			return path, []string{"--teleport"}, nil
		}
		if req.Teleport != "" {
			if !ValidCloudTarget(req.Teleport) {
				return "", nil, fmt.Errorf("invalid cloud session")
			}
			return path, []string{"--teleport", req.Teleport}, nil
		}
		if req.CloudPrompt != "" {
			if strings.ContainsAny(req.CloudPrompt, "\r\n\"%") {
				return "", nil, fmt.Errorf("invalid cloud prompt")
			}
			args := []string{"--cloud", req.CloudPrompt}
			if req.Model != "" {
				args = append([]string{"--model", req.Model}, args...)
			}
			return path, args, nil
		}
		var args []string
		switch {
		case req.Resume != "":
			args = []string{"--resume", req.Resume}
		case req.NewSessionID != "":
			args = []string{"--session-id", req.NewSessionID}
			if req.Name != "" {
				args = append(args, "--name", req.Name)
			}
		}
		if req.Settings != "" {
			args = append(args, "--settings", req.Settings)
		}
		if req.SystemPromptFile != "" {
			args = append(args, "--append-system-prompt-file", req.SystemPromptFile)
		}
		if req.MCPConfig != "" {
			args = append(args, "--mcp-config", req.MCPConfig)
		}
		if req.Model != "" {
			args = append(args, "--model", req.Model)
		}
		if req.Effort != "" {
			args = append(args, "--effort", req.Effort)
		}
		if req.PermissionMode != "" {
			args = append(args, "--permission-mode", req.PermissionMode)
		}
		return path, args, nil
	case Codex:
		path, err := m.lookPath("codex")
		if err != nil && req.Update {
			return m.npmInstall("Codex", "@openai/codex")
		}
		if err != nil {
			return "", nil, fmt.Errorf("Codex is not installed or not on the PATH")
		}
		if req.Update {
			return path, []string{"update"}, nil
		}
		var args []string
		if req.Resume != "" {
			args = []string{"resume", req.Resume}
		}
		if req.Model != "" {
			args = append(args, "-m", req.Model)
		}
		if req.Effort != "" {
			args = append(args, "-c", "model_reasoning_effort="+req.Effort)
		}
		args = append(args, codexModeArgs(req.PermissionMode)...)
		for _, kv := range req.CodexConfig {
			args = append(args, "-c", kv)
		}
		if req.CodexInstructions != "" {
			path, args = m.withInstructions(path, args, req.CodexInstructions)
		}
		return path, args, nil
	case Shell:
		if path, err := m.lookPath("pwsh"); err == nil {
			return path, []string{"-NoLogo"}, nil
		}
		if path, err := m.lookPath("powershell"); err == nil {
			return path, []string{"-NoLogo"}, nil
		}
		if sh := os.Getenv("SHELL"); sh != "" {
			return sh, nil, nil
		}
		return "", nil, fmt.Errorf("no shell found")
	}
	return "", nil, fmt.Errorf("unknown terminal kind %q", req.Kind)
}

// withInstructions adds Codex's developer_instructions, a text of several lines.
// npm's codex.cmd goes through cmd.exe, which would cut and reread it: there the
// script it runs is started with node itself. Without node the text is left out.
func (m *Manager) withInstructions(path string, args []string, text string) (string, []string) {
	if strings.EqualFold(filepath.Ext(path), ".cmd") {
		dir := filepath.Dir(path)
		script := filepath.Join(dir, "node_modules", "@openai", "codex", "bin", "codex.js")
		if _, err := os.Stat(script); err != nil {
			return path, args
		}
		node := filepath.Join(dir, "node.exe")
		if _, err := os.Stat(node); err != nil {
			if node, err = m.lookPath("node"); err != nil {
				return path, args
			}
		}
		path, args = node, append([]string{script}, args...)
	}
	quoted, err := json.Marshal(text) // a JSON string is a TOML string too
	if err != nil {
		return path, args
	}
	return path, append(args, "-c", "developer_instructions="+string(quoted))
}

// claudeInstall installs Claude Code with its native installer, which needs no
// Node.js (https://code.claude.com/docs/en/setup), in the terminal the user watches.
func (m *Manager) claudeInstall() (string, []string, error) {
	if runtime.GOOS == "windows" {
		ps, err := m.powerShell()
		if err != nil {
			return "", nil, fmt.Errorf("installing Claude Code needs PowerShell")
		}
		return ps, []string{"-NoLogo", "-NoProfile", "-ExecutionPolicy", "Bypass", "-Command", "irm https://claude.ai/install.ps1 | iex"}, nil
	}
	sh, err := m.lookPath("bash")
	if err != nil {
		return "", nil, fmt.Errorf("installing Claude Code needs bash and curl")
	}
	return sh, []string{"-c", "curl -fsSL https://claude.ai/install.sh | bash"}, nil
}

// installTool installs a tool the agents need, in the terminal the user watches.
func (m *Manager) installTool(name string) (string, []string, error) {
	if name != "git" || runtime.GOOS != "windows" {
		return "", nil, fmt.Errorf("unknown tool %q", name)
	}
	ps, err := m.powerShell()
	if err != nil {
		return "", nil, fmt.Errorf("installing Git needs PowerShell")
	}
	if _, err := m.lookPath("winget"); err == nil {
		return ps, []string{"-NoLogo", "-NoProfile", "-Command", "winget install -e --id Git.Git --accept-source-agreements --accept-package-agreements"}, nil
	}
	// No winget (some editions, Windows Sandbox): Git for Windows' own installer from its
	// GitHub release, for this user only, so no administrator rights are asked.
	return ps, []string{"-NoLogo", "-NoProfile", "-ExecutionPolicy", "Bypass", "-Command", gitDirectScript}, nil
}

// gitDirectScript downloads the latest Git for Windows installer and runs it silently for this user.
const gitDirectScript = `$ErrorActionPreference = 'Stop'; $ProgressPreference = 'SilentlyContinue'; ` +
	`[Net.ServicePointManager]::SecurityProtocol = [Net.SecurityProtocolType]::Tls12; ` +
	`$arch = if ($env:PROCESSOR_ARCHITECTURE -eq 'ARM64') { 'arm64' } else { '64-bit' }; ` +
	`$r = Invoke-RestMethod -UseBasicParsing https://api.github.com/repos/git-for-windows/git/releases/latest; ` +
	`$a = $r.assets | Where-Object { $_.name -match ('^Git-[0-9.]+-' + $arch + '\.exe$') } | Select-Object -First 1; ` +
	`if (-not $a) { throw 'Git installer not found: https://git-scm.com/download/win' }; ` +
	`$f = Join-Path $env:TEMP $a.name; Write-Host ('Download ' + $a.name + ' ...'); ` +
	`Invoke-WebRequest -UseBasicParsing $a.browser_download_url -OutFile $f; ` +
	`Write-Host 'Install Git for Windows ...'; ` +
	`Start-Process -Wait $f -ArgumentList '/VERYSILENT','/NORESTART','/SP-','/CURRENTUSER'; ` +
	`Remove-Item $f -ErrorAction SilentlyContinue; Write-Host 'Git for Windows installed.'`

func (m *Manager) powerShell() (string, error) {
	if p, err := m.lookPath("powershell"); err == nil {
		return p, nil
	}
	return m.lookPath("pwsh")
}

// npmInstall installs a CLI that is not there yet from its npm package, the way
// its own guide does ("npm install -g @openai/codex"), in the terminal the user watches.
// Without Node.js, Windows gets it from winget first.
func (m *Manager) npmInstall(name, pkg string) (string, []string, error) {
	npm, err := m.lookPath("npm")
	if err == nil {
		return npm, []string{"install", "-g", pkg + "@latest"}, nil
	}
	if runtime.GOOS == "windows" {
		ps, perr := m.powerShell()
		_, werr := m.lookPath("winget")
		if perr == nil && werr == nil {
			script := "winget install -e --id OpenJS.NodeJS.LTS --accept-source-agreements --accept-package-agreements; " +
				"$npm = Join-Path $env:ProgramFiles 'nodejs\\npm.cmd'; " +
				"if (-not (Test-Path $npm)) { Write-Error 'Node.js was not installed'; exit 1 }; " +
				"& $npm install -g " + pkg + "@latest"
			return ps, []string{"-NoLogo", "-NoProfile", "-ExecutionPolicy", "Bypass", "-Command", script}, nil
		}
	}
	return "", nil, fmt.Errorf("%s is not installed, and installing it needs Node.js (npm): https://nodejs.org", name)
}

// ValidCloudTarget accepts a cloud session id (letters, digits, _ and -) or a
// https://claude.ai/code/... link.
func ValidCloudTarget(s string) bool {
	if len(s) == 0 || len(s) > 300 {
		return false
	}
	if strings.HasPrefix(s, "https://claude.ai/code/") {
		for _, r := range s {
			if r <= ' ' || r == '"' || r == '\\' || r == '`' || r > '~' {
				return false
			}
		}
		return true
	}
	for _, r := range s {
		if !(r == '-' || r == '_' || r >= '0' && r <= '9' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z') {
			return false
		}
	}
	return true
}

// validOption accepts model and effort names: letters, digits and . _ - [ ] (as in "opus[1m]").
func validOption(s string) bool {
	if len(s) > 80 {
		return false
	}
	for _, r := range s {
		if !(r == '-' || r == '.' || r == '_' || r == '[' || r == ']' || r >= '0' && r <= '9' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z') {
			return false
		}
	}
	return true
}

// validSessionID accepts the ids Claude and Codex use: letters, digits and dashes.
func validSessionID(id string) bool {
	if len(id) == 0 || len(id) > 80 {
		return false
	}
	for _, r := range id {
		if !(r == '-' || r >= '0' && r <= '9' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z') {
			return false
		}
	}
	return true
}

func newID() string {
	b := make([]byte, 12)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// NewID returns a fresh terminal id, for a caller that needs it before Start.
func NewID() string { return newID() }

// validMode accepts the permission modes each CLI takes ("" = none chosen).
func validMode(kind Kind, mode string) bool {
	if mode == "" {
		return true
	}
	switch kind {
	case Claude:
		switch mode {
		case "default", "auto", "acceptEdits", "plan", "bypassPermissions":
			return true
		}
	case Codex:
		return mode == "default" || codexModeArgs(mode) != nil
	}
	return false
}

// codexModeArgs are Codex's overrides for a permission mode, as CodeCLI maps
// them: acceptEdits writes in the project with no questions, bypassPermissions
// drops the sandbox too. The default keeps the user's config.toml.
func codexModeArgs(mode string) []string {
	switch mode {
	case "acceptEdits":
		return []string{"-c", "sandbox_mode=workspace-write", "-c", "approval_policy=never"}
	case "bypassPermissions":
		return []string{"-c", "sandbox_mode=danger-full-access", "-c", "approval_policy=never"}
	}
	return nil
}
