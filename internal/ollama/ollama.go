// Package ollama makes Ollama a GodCLI agent: it finds, installs and starts Ollama, lists and
// downloads its models, and runs GodCLI's own agent loop on them (agent.go).
package ollama

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/giorgiomanieri/godcli/internal/gitcli"
)

// Name is the provider name.
const Name = "ollama"

// InstallerURL is Ollama's official Windows installer.
const InstallerURL = "https://ollama.com/download/OllamaSetup.exe"

// BaseURL is the local Ollama server (OLLAMA_HOST when set).
func BaseURL() string {
	h := strings.TrimSpace(os.Getenv("OLLAMA_HOST"))
	if h == "" || strings.HasPrefix(h, "0.0.0.0") {
		return "http://127.0.0.1:11434"
	}
	if !strings.Contains(h, "://") {
		h = "http://" + h
	}
	return strings.TrimRight(h, "/")
}

// Exe is ollama's program, empty when it is not installed.
func Exe() string { return exe() }

// exe finds the program; tests replace it.
var exe = func() string {
	if p, err := exec.LookPath("ollama"); err == nil {
		return p
	}
	if la := os.Getenv("LOCALAPPDATA"); la != "" {
		p := filepath.Join(la, "Programs", "Ollama", "ollama.exe")
		if _, err := os.Stat(p); err == nil {
			return p
		}
	}
	return ""
}

var client = &http.Client{Timeout: 10 * time.Second}

func getJSON(ctx context.Context, path string, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, BaseURL()+path, nil)
	if err != nil {
		return err
	}
	res, err := client.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return fmt.Errorf("HTTP %d", res.StatusCode)
	}
	return json.NewDecoder(io.LimitReader(res.Body, 16<<20)).Decode(out)
}

// Version is the running server's version, else the installed program's, else "".
func Version(ctx context.Context) string {
	var v struct {
		Version string `json:"version"`
	}
	if getJSON(ctx, "/api/version", &v) == nil && v.Version != "" {
		return v.Version
	}
	if Exe() != "" {
		return "?"
	}
	return ""
}

// Running reports whether the server answers.
func Running(ctx context.Context) bool {
	var v map[string]any
	return getJSON(ctx, "/api/version", &v) == nil
}

// Model is a downloaded model.
type Model struct {
	Name       string `json:"name"`
	Size       int64  `json:"size"`
	Family     string `json:"family,omitempty"`
	Parameters string `json:"parameters,omitempty"`
	Quant      string `json:"quantization,omitempty"`
	Modified   string `json:"modified,omitempty"`
}

// Models lists the downloaded models, by name.
func Models(ctx context.Context) ([]Model, error) {
	var r struct {
		Models []struct {
			Name       string `json:"name"`
			Size       int64  `json:"size"`
			ModifiedAt string `json:"modified_at"`
			Details    struct {
				Family string `json:"family"`
				Params string `json:"parameter_size"`
				Quant  string `json:"quantization_level"`
			} `json:"details"`
		} `json:"models"`
	}
	if err := getJSON(ctx, "/api/tags", &r); err != nil {
		return nil, err
	}
	out := []Model{}
	for _, m := range r.Models {
		out = append(out, Model{Name: m.Name, Size: m.Size, Family: m.Details.Family, Parameters: m.Details.Params, Quant: m.Details.Quant, Modified: m.ModifiedAt})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

// ModelInfo is what /api/show says of a model that GodCLI uses.
type ModelInfo struct {
	Context int
	Tools   bool
}

// Show reads a model's context window and whether it takes tools.
func Show(ctx context.Context, model string) (ModelInfo, error) {
	body, _ := json.Marshal(map[string]string{"model": model})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, BaseURL()+"/api/show", bytes.NewReader(body))
	if err != nil {
		return ModelInfo{}, err
	}
	res, err := client.Do(req)
	if err != nil {
		return ModelInfo{}, err
	}
	defer res.Body.Close()
	var r struct {
		Info         map[string]any `json:"model_info"`
		Capabilities []string       `json:"capabilities"`
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, 64<<20)).Decode(&r); err != nil {
		return ModelInfo{}, err
	}
	var mi ModelInfo
	for k, v := range r.Info {
		if strings.HasSuffix(k, ".context_length") {
			if f, ok := v.(float64); ok {
				mi.Context = int(f)
			}
		}
	}
	for _, c := range r.Capabilities {
		if c == "tools" {
			mi.Tools = true
		}
	}
	return mi, nil
}

// ── Operations: install, start, pull ─────────────────────────────────────────

// Op is the state of a long operation, for the settings.
type Op struct {
	Busy      bool   `json:"busy"`
	Step      string `json:"step,omitempty"`
	Completed int64  `json:"completed,omitempty"`
	Total     int64  `json:"total,omitempty"`
	Error     string `json:"error,omitempty"`
}

var (
	opMu    sync.Mutex
	install Op
	pulls   = map[string]*Op{}
)

// State is what the settings show.
type State struct {
	Installed  bool          `json:"installed"`
	Running    bool          `json:"running"`
	Version    string        `json:"version,omitempty"`
	Models     []Model       `json:"models"`
	ModelsDir  string        `json:"modelsDir"`
	Install    Op            `json:"install"`
	Pulls      map[string]Op `json:"pulls"`
	CanInstall bool          `json:"canInstall"`
}

// GetState reads everything the settings show.
func GetState(ctx context.Context) State {
	st := State{Installed: Exe() != "", Running: Running(ctx), Models: []Model{}, ModelsDir: ModelsDir(), Pulls: map[string]Op{}, CanInstall: runtime.GOOS == "windows"}
	if st.Running {
		st.Installed = true
		st.Version = Version(ctx)
		if m, err := Models(ctx); err == nil {
			st.Models = m
		}
	}
	opMu.Lock()
	st.Install = install
	for k, v := range pulls {
		st.Pulls[k] = *v
	}
	opMu.Unlock()
	return st
}

// ModelsDir is where Ollama keeps models: OLLAMA_MODELS, else its default.
func ModelsDir() string {
	if v := userEnv("OLLAMA_MODELS"); v != "" {
		return v
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".ollama", "models")
}

// SetModelsDir saves OLLAMA_MODELS for the user (Ollama reads it when it starts).
func SetModelsDir(dir string) error {
	dir = strings.TrimSpace(dir)
	if dir != "" {
		if !filepath.IsAbs(dir) {
			return errors.New("the folder must be an absolute path")
		}
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
	}
	os.Setenv("OLLAMA_MODELS", dir)
	return setUserEnv("OLLAMA_MODELS", dir)
}

func userEnv(name string) string {
	if runtime.GOOS == "windows" {
		cmd := exec.Command("powershell", "-NoProfile", "-Command", "[Environment]::GetEnvironmentVariable('"+name+"','User')")
		gitcli.HideWindow(cmd)
		if out, err := cmd.Output(); err == nil {
			if v := strings.TrimSpace(string(out)); v != "" {
				return v
			}
		}
	}
	return os.Getenv(name)
}

func setUserEnv(name, value string) error {
	if runtime.GOOS != "windows" {
		return nil
	}
	v := "'" + strings.ReplaceAll(value, "'", "''") + "'"
	if value == "" {
		v = "$null"
	}
	cmd := exec.Command("powershell", "-NoProfile", "-Command", "[Environment]::SetEnvironmentVariable('"+name+"',"+v+",'User')")
	gitcli.HideWindow(cmd)
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("%v: %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}

// Start starts "ollama serve" when the server does not answer, and waits for it.
func Start(ctx context.Context) error {
	if Running(ctx) {
		return nil
	}
	exe := Exe()
	if exe == "" {
		return errors.New("Ollama is not installed")
	}
	cmd := exec.Command(exe, "serve")
	gitcli.HideWindow(cmd)
	cmd.Env = os.Environ()
	if d := userEnv("OLLAMA_MODELS"); d != "" {
		cmd.Env = append(cmd.Env, "OLLAMA_MODELS="+d)
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	go cmd.Wait()
	for i := 0; i < 60; i++ {
		if Running(ctx) {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(500 * time.Millisecond):
		}
	}
	return errors.New("Ollama started but does not answer")
}

func setInstall(f func(*Op)) {
	opMu.Lock()
	f(&install)
	opMu.Unlock()
}

// Install downloads Ollama's official installer, checks its signature, runs it without
// windows and starts the server. It returns at once; GetState follows it.
func Install() error {
	if runtime.GOOS != "windows" {
		return errors.New("install Ollama from ollama.com")
	}
	opMu.Lock()
	if install.Busy {
		opMu.Unlock()
		return errors.New("Ollama is already being installed")
	}
	install = Op{Busy: true, Step: "download"}
	opMu.Unlock()
	go func() {
		err := runInstall()
		setInstall(func(o *Op) {
			o.Busy, o.Step = false, ""
			if err != nil {
				o.Error = err.Error()
			}
		})
	}()
	return nil
}

func runInstall() error {
	dir, err := os.MkdirTemp("", "godcli-ollama-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	setup := filepath.Join(dir, "OllamaSetup.exe")
	if err := download(InstallerURL, setup); err != nil {
		return fmt.Errorf("download: %w", err)
	}
	setInstall(func(o *Op) { o.Step = "verify" })
	check := exec.Command("powershell", "-NoProfile", "-Command",
		"$s=Get-AuthenticodeSignature -LiteralPath '"+strings.ReplaceAll(setup, "'", "''")+"'; $s.Status.ToString() + '|' + $s.SignerCertificate.Subject")
	gitcli.HideWindow(check)
	out, err := check.Output()
	sig := strings.TrimSpace(string(out))
	if err != nil || !strings.HasPrefix(sig, "Valid|") || !strings.Contains(sig, "O=Ollama Inc.") {
		return fmt.Errorf("the installer's signature is not Ollama's (%s)", sig)
	}
	setInstall(func(o *Op) { o.Step = "install" })
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
	defer cancel()
	run := exec.CommandContext(ctx, setup, "/VERYSILENT", "/NORESTART", "/SUPPRESSMSGBOXES")
	if out, err := run.CombinedOutput(); err != nil {
		return fmt.Errorf("the installer failed: %v %s", err, strings.TrimSpace(string(out)))
	}
	setInstall(func(o *Op) { o.Step = "start" })
	return Start(context.Background())
}

// download saves url to path, reporting the bytes in the install state.
func download(url, path string) error {
	res, err := http.Get(url)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return fmt.Errorf("HTTP %d", res.StatusCode)
	}
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	defer f.Close()
	setInstall(func(o *Op) { o.Total = res.ContentLength })
	buf := make([]byte, 1<<20)
	var done int64
	for {
		n, err := res.Body.Read(buf)
		if n > 0 {
			if _, werr := f.Write(buf[:n]); werr != nil {
				return werr
			}
			done += int64(n)
			setInstall(func(o *Op) { o.Completed = done })
		}
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
	}
}

// Pull downloads a model ("qwen3:8b"); it returns at once and GetState follows it.
func Pull(model string) error {
	model = strings.TrimSpace(model)
	if model == "" || len(model) > 200 || strings.ContainsAny(model, " \t\r\n\"'") {
		return errors.New("invalid model name")
	}
	opMu.Lock()
	if p := pulls[model]; p != nil && p.Busy {
		opMu.Unlock()
		return errors.New("this model is already downloading")
	}
	op := &Op{Busy: true, Step: "start"}
	pulls[model] = op
	opMu.Unlock()
	go func() {
		err := runPull(model, op)
		opMu.Lock()
		op.Busy = false
		if err != nil {
			op.Error = err.Error()
		} else {
			delete(pulls, model)
		}
		opMu.Unlock()
	}()
	return nil
}

func runPull(model string, op *Op) error {
	if err := Start(context.Background()); err != nil {
		return err
	}
	body, _ := json.Marshal(map[string]any{"model": model, "stream": true})
	res, err := http.Post(BaseURL()+"/api/pull", "application/json", bytes.NewReader(body))
	if err != nil {
		return err
	}
	defer res.Body.Close()
	sc := bufio.NewScanner(res.Body)
	sc.Buffer(make([]byte, 64<<10), 4<<20)
	for sc.Scan() {
		var e struct {
			Status    string `json:"status"`
			Total     int64  `json:"total"`
			Completed int64  `json:"completed"`
			Error     string `json:"error"`
		}
		if json.Unmarshal(sc.Bytes(), &e) != nil {
			continue
		}
		if e.Error != "" {
			return errors.New(e.Error)
		}
		opMu.Lock()
		op.Step = e.Status
		if e.Total > 0 {
			op.Total, op.Completed = e.Total, e.Completed
		}
		opMu.Unlock()
	}
	return sc.Err()
}

// Delete removes a downloaded model.
func Delete(ctx context.Context, model string) error {
	body, _ := json.Marshal(map[string]string{"model": model})
	req, err := http.NewRequestWithContext(ctx, http.MethodDelete, BaseURL()+"/api/delete", bytes.NewReader(body))
	if err != nil {
		return err
	}
	res, err := client.Do(req)
	if err != nil {
		return err
	}
	res.Body.Close()
	if res.StatusCode != 200 {
		return fmt.Errorf("HTTP %d", res.StatusCode)
	}
	return nil
}
