package ollama

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"time"

	"github.com/giorgiomanieri/godcli/internal/agentcfg"
	"github.com/giorgiomanieri/godcli/internal/gitcli"
	"github.com/giorgiomanieri/godcli/internal/localagent"
)

// The agent loop GodCLI runs on an Ollama model: the model asks for tools (its own file,
// search and command tools, and the MCP servers it was lent) until it answers in text.

// Message is one message of an Ollama chat, as /api/chat takes it and as sessions keep it.
type Message struct {
	Role      string     `json:"role"`
	Content   string     `json:"content"`
	Thinking  string     `json:"thinking,omitempty"`
	ToolCalls []ToolCall `json:"tool_calls,omitempty"`
	ToolName  string     `json:"tool_name,omitempty"`
	// ToolCallID ties a tool result to its call (OpenAI-compatible APIs).
	ToolCallID string `json:"tool_call_id,omitempty"`
}

// ToolCall is a call the model asks for.
type ToolCall struct {
	ID       string `json:"id,omitempty"`
	Function struct {
		Name      string          `json:"name"`
		Arguments json.RawMessage `json:"arguments"`
	} `json:"function"`
}

// Options are one run of the loop.
type Options struct {
	Dir     string
	Model   string
	Write   bool
	Servers []agentcfg.MCPLaunch
	// History are the earlier messages of the session (nil for a new one).
	History []Message
	Task    string
	// Emit gets each step (thinking, tool_call, tool_result, text, final).
	Emit func(localagent.Event)
	// Backend is the model to ask; nil is Model on the local Ollama.
	Backend Backend
	// System is added to the instructions (the work-queue rules); "" for none.
	System string
}

// Backend gives the model's next message for a conversation and the tools it may call.
type Backend interface {
	Next(ctx context.Context, msgs []Message, tools []map[string]any) (Message, error)
}

// ollamaBackend is a model of the local Ollama, with the context window it is asked for.
type ollamaBackend struct {
	model  string
	numCtx int
}

func (b *ollamaBackend) Next(ctx context.Context, msgs []Message, tools []map[string]any) (Message, error) {
	if b.numCtx == 0 {
		b.numCtx = contextFor(ctx, b.model)
	}
	return chatOnce(ctx, b.model, msgs, tools, b.numCtx)
}

const (
	maxSteps      = 80
	maxToolOutput = 24 << 10
	defaultCtx    = 32768
)

const systemPrompt = `Sei un agente di programmazione che lavora sul computer dell'utente, nella cartella %s (sistema: %s). Usa gli strumenti per leggere, cercare e, se ti è permesso, modificare file ed eseguire comandi: non inventare il contenuto dei file. I percorsi relativi partono dalla cartella di lavoro. Lavora a passi brevi, controlla i risultati e alla fine rispondi in testo, nella lingua dell'utente, con un resoconto chiaro di cosa hai fatto e trovato.%s`

type tool struct {
	def map[string]any
	run func(ctx context.Context, args json.RawMessage) (string, bool)
}

func fn(name, desc string, props map[string]any, required ...string) map[string]any {
	params := map[string]any{"type": "object", "properties": props}
	if len(required) > 0 {
		params["required"] = required
	}
	return map[string]any{"type": "function", "function": map[string]any{"name": name, "description": desc, "parameters": params}}
}

func sp(desc string) map[string]any { return map[string]any{"type": "string", "description": desc} }
func ip(desc string) map[string]any { return map[string]any{"type": "integer", "description": desc} }

// inside resolves p in dir and refuses what leads out of it.
func inside(dir, p string) (string, error) {
	if p == "" {
		p = "."
	}
	if !filepath.IsAbs(p) {
		p = filepath.Join(dir, p)
	}
	p = filepath.Clean(p)
	rel, err := filepath.Rel(dir, p)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", errors.New("the path is outside the working folder: " + p)
	}
	return p, nil
}

func clip(s string) string {
	if len(s) > maxToolOutput {
		return s[:maxToolOutput] + fmt.Sprintf("\n[… %d caratteri omessi]", len(s)-maxToolOutput)
	}
	return s
}

var skipDirs = map[string]bool{".git": true, "node_modules": true, "dist": true, "build": true, ".venv": true, "__pycache__": true, "target": true, "vendor": true}

// builtinTools are the agent's own tools; write adds those that change things.
func builtinTools(dir string, write bool) map[string]tool {
	t := map[string]tool{}
	t["read_file"] = tool{fn("read_file", "Legge un file di testo, con i numeri di riga. Per i file lunghi usa offset e limit.",
		map[string]any{"path": sp("Il file."), "offset": ip("La prima riga, da 1."), "limit": ip("Quante righe (predefinito 400).")}, "path"),
		func(_ context.Context, raw json.RawMessage) (string, bool) {
			var a struct {
				Path          string
				Offset, Limit int
			}
			_ = json.Unmarshal(raw, &a)
			p, err := inside(dir, a.Path)
			if err != nil {
				return err.Error(), true
			}
			b, err := os.ReadFile(p)
			if err != nil {
				return err.Error(), true
			}
			lines := strings.Split(string(b), "\n")
			if a.Offset < 1 {
				a.Offset = 1
			}
			if a.Limit < 1 {
				a.Limit = 400
			}
			var out strings.Builder
			for i := a.Offset - 1; i < len(lines) && i < a.Offset-1+a.Limit; i++ {
				fmt.Fprintf(&out, "%d\t%s\n", i+1, strings.TrimRight(lines[i], "\r"))
			}
			if end := a.Offset - 1 + a.Limit; end < len(lines) {
				fmt.Fprintf(&out, "[altre %d righe: usa offset %d]\n", len(lines)-end, end+1)
			}
			return clip(out.String()), false
		}}
	t["list_dir"] = tool{fn("list_dir", "Elenca file e cartelle di una cartella.", map[string]any{"path": sp("La cartella (predefinita: quella di lavoro).")}),
		func(_ context.Context, raw json.RawMessage) (string, bool) {
			var a struct{ Path string }
			_ = json.Unmarshal(raw, &a)
			p, err := inside(dir, a.Path)
			if err != nil {
				return err.Error(), true
			}
			ents, err := os.ReadDir(p)
			if err != nil {
				return err.Error(), true
			}
			var out strings.Builder
			for _, e := range ents {
				if e.IsDir() {
					out.WriteString(e.Name() + "/\n")
				} else if info, err := e.Info(); err == nil {
					fmt.Fprintf(&out, "%s (%d byte)\n", e.Name(), info.Size())
				}
			}
			return clip(out.String()), false
		}}
	t["search_files"] = tool{fn("search_files", "Cerca un'espressione regolare nei file di testo della cartella di lavoro (salta .git, node_modules e simili). Restituisce file:riga: testo.",
		map[string]any{"pattern": sp("L'espressione regolare (Go/RE2)."), "path": sp("La cartella o il file (predefinito: quella di lavoro)."), "glob": sp("Filtro sui nomi, per esempio *.go.")}, "pattern"),
		func(ctx context.Context, raw json.RawMessage) (string, bool) {
			var a struct{ Pattern, Path, Glob string }
			_ = json.Unmarshal(raw, &a)
			if strings.TrimSpace(a.Pattern) == "" {
				return "manca pattern: l'espressione regolare da cercare nei file", true
			}
			re, err := regexp.Compile(a.Pattern)
			if err != nil {
				return err.Error(), true
			}
			root, err := inside(dir, a.Path)
			if err != nil {
				return err.Error(), true
			}
			var out strings.Builder
			hits := 0
			_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
				if err != nil || ctx.Err() != nil || hits >= 200 {
					return filepath.SkipDir
				}
				if d.IsDir() {
					if skipDirs[d.Name()] && p != root {
						return filepath.SkipDir
					}
					return nil
				}
				if a.Glob != "" {
					if ok, _ := filepath.Match(a.Glob, d.Name()); !ok {
						return nil
					}
				}
				if info, err := d.Info(); err != nil || info.Size() > 2<<20 {
					return nil
				}
				b, err := os.ReadFile(p)
				if err != nil || bytes.IndexByte(b[:min(len(b), 8000)], 0) >= 0 {
					return nil
				}
				rel, _ := filepath.Rel(dir, p)
				for i, line := range strings.Split(string(b), "\n") {
					if re.MatchString(line) {
						if len(line) > 300 {
							line = line[:300] + "…"
						}
						fmt.Fprintf(&out, "%s:%d: %s\n", rel, i+1, strings.TrimSpace(line))
						if hits++; hits >= 200 {
							out.WriteString("[fermato a 200 risultati]\n")
							break
						}
					}
				}
				return nil
			})
			if out.Len() == 0 {
				return "nessun risultato", false
			}
			return clip(out.String()), false
		}}
	if !write {
		return t
	}
	t["write_file"] = tool{fn("write_file", "Crea o sostituisce un file con il contenuto dato.", map[string]any{"path": sp("Il file."), "content": sp("Il contenuto completo.")}, "path", "content"),
		func(_ context.Context, raw json.RawMessage) (string, bool) {
			var a struct{ Path, Content string }
			_ = json.Unmarshal(raw, &a)
			p, err := inside(dir, a.Path)
			if err != nil {
				return err.Error(), true
			}
			if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
				return err.Error(), true
			}
			if err := os.WriteFile(p, []byte(a.Content), 0o644); err != nil {
				return err.Error(), true
			}
			return fmt.Sprintf("scritto %s (%d byte)", a.Path, len(a.Content)), false
		}}
	t["edit_file"] = tool{fn("edit_file", "Sostituisce in un file un testo esatto (che deve comparire una volta sola) con un altro.",
		map[string]any{"path": sp("Il file."), "old": sp("Il testo da sostituire, esatto."), "new": sp("Il testo nuovo.")}, "path", "old", "new"),
		func(_ context.Context, raw json.RawMessage) (string, bool) {
			var a struct{ Path, Old, New string }
			_ = json.Unmarshal(raw, &a)
			p, err := inside(dir, a.Path)
			if err != nil {
				return err.Error(), true
			}
			b, err := os.ReadFile(p)
			if err != nil {
				return err.Error(), true
			}
			s := string(b)
			old := a.Old
			if strings.Count(s, old) == 0 && strings.Contains(s, "\r\n") {
				old = strings.ReplaceAll(old, "\n", "\r\n")
				a.New = strings.ReplaceAll(a.New, "\n", "\r\n")
			}
			switch n := strings.Count(s, old); {
			case old == "" || n == 0:
				return "il testo da sostituire non è nel file", true
			case n > 1:
				return fmt.Sprintf("il testo compare %d volte: allarga il contesto", n), true
			}
			if err := os.WriteFile(p, []byte(strings.Replace(s, old, a.New, 1)), 0o644); err != nil {
				return err.Error(), true
			}
			return "modificato " + a.Path, false
		}}
	shell := "PowerShell"
	if runtime.GOOS != "windows" {
		shell = "sh"
	}
	t["run_command"] = tool{fn("run_command", "Esegue un comando "+shell+" nella cartella di lavoro e restituisce l'output (massimo 10 minuti).",
		map[string]any{"command": sp("Il comando."), "timeout_seconds": ip("Limite in secondi (predefinito 120).")}, "command"),
		func(ctx context.Context, raw json.RawMessage) (string, bool) {
			var a struct {
				Command string
				Timeout int `json:"timeout_seconds"`
			}
			_ = json.Unmarshal(raw, &a)
			if a.Timeout <= 0 || a.Timeout > 600 {
				a.Timeout = 120
			}
			ctx, cancel := context.WithTimeout(ctx, time.Duration(a.Timeout)*time.Second)
			defer cancel()
			var cmd *exec.Cmd
			if runtime.GOOS == "windows" {
				cmd = exec.CommandContext(ctx, "powershell", "-NoProfile", "-NonInteractive", "-Command", a.Command)
			} else {
				cmd = exec.CommandContext(ctx, "sh", "-c", a.Command)
			}
			gitcli.HideWindow(cmd)
			cmd.Dir = dir
			out, err := cmd.CombinedOutput()
			s := string(out)
			if ctx.Err() == context.DeadlineExceeded {
				return clip(s + "\n[tempo scaduto]"), true
			}
			if err != nil {
				return clip(s + "\n[" + err.Error() + "]"), true
			}
			if s == "" {
				s = "(nessun output)"
			}
			return clip(s), false
		}}
	return t
}

// Run runs the loop until the model answers; it returns the answer and the whole history.
func Run(ctx context.Context, o Options) (string, []Message, error) {
	emit := o.Emit
	if emit == nil {
		emit = func(localagent.Event) {}
	}
	tools := builtinTools(o.Dir, o.Write)
	var clients []*mcpClient
	defer func() {
		for _, c := range clients {
			c.Close()
		}
	}()
	var lent []string
	for _, s := range o.Servers {
		c, err := connectMCP(ctx, s, o.Dir)
		if err != nil {
			return "", o.History, err
		}
		clients = append(clients, c)
		list, err := c.tools(ctx)
		if err != nil {
			return "", o.History, fmt.Errorf("%s: %w", s.Name, err)
		}
		lent = append(lent, s.Name)
		for _, mt := range list {
			mt, c := mt, c
			name := "mcp__" + s.Name + "__" + mt.Name
			params := map[string]any{"type": "object"}
			_ = json.Unmarshal(mt.InputSchema, &params)
			desc := mt.Description
			if len(desc) > 1200 {
				desc = desc[:1200] + "…"
			}
			tools[name] = tool{map[string]any{"type": "function", "function": map[string]any{"name": name, "description": desc, "parameters": params}},
				func(ctx context.Context, args json.RawMessage) (string, bool) {
					out, isErr, err := c.callTool(ctx, mt.Name, args)
					if err != nil {
						return err.Error(), true
					}
					return clip(out), isErr
				}}
		}
	}
	names := make([]string, 0, len(tools))
	for n := range tools {
		names = append(names, n)
	}
	sort.Strings(names)
	defs := make([]map[string]any, 0, len(names))
	for _, n := range names {
		defs = append(defs, tools[n].def)
	}

	msgs := append([]Message(nil), o.History...)
	{
		extra := ""
		if !o.Write {
			extra = " Sei in sola lettura: non puoi modificare file né eseguire comandi."
		}
		if len(lent) > 0 {
			extra += " Hai anche gli strumenti dei server MCP " + strings.Join(lent, ", ") + " (mcp__<server>__<strumento>): per ciò che riguarda quei programmi usa quelli, non i tuoi strumenti per i file."
		}
		if o.Model != "" {
			// Models trained on other models' answers often name the wrong one: say which runs.
			extra += " Il modello che sta rispondendo è " + o.Model + ", eseguito tramite GodCLI: se ti chiedono chi sei, rispondi con questo nome."
		}
		sys := fmt.Sprintf(systemPrompt, o.Dir, runtime.GOOS, extra)
		if o.System != "" {
			sys += "\n\n" + o.System
		}
		// Rebuilt each turn, so a session that goes on gets the current rules too.
		if len(msgs) > 0 && msgs[0].Role == "system" {
			msgs[0] = Message{Role: "system", Content: sys}
		} else {
			msgs = append([]Message{{Role: "system", Content: sys}}, msgs...)
		}
	}
	msgs = append(msgs, Message{Role: "user", Content: o.Task})
	backend := o.Backend
	if backend == nil {
		backend = &ollamaBackend{model: o.Model}
	}
	callN := 0
	for step := 0; step < maxSteps; step++ {
		reply, err := backend.Next(ctx, msgs, defs)
		if err != nil {
			return "", msgs, err
		}
		for i := range reply.ToolCalls {
			if reply.ToolCalls[i].ID == "" {
				reply.ToolCalls[i].ID = fmt.Sprintf("call_%d", callN+i+1)
			}
		}
		msgs = append(msgs, reply)
		if t := strings.TrimSpace(reply.Thinking); t != "" {
			emit(localagent.Event{Type: "thinking", Text: t})
		}
		if len(reply.ToolCalls) == 0 {
			text := strings.TrimSpace(reply.Content)
			emit(localagent.Event{Type: "text", Text: text})
			emit(localagent.Event{Type: "final", Text: text})
			return text, msgs, nil
		}
		if t := strings.TrimSpace(reply.Content); t != "" {
			emit(localagent.Event{Type: "text", Text: t})
		}
		for _, tc := range reply.ToolCalls {
			callN++
			id := tc.ID
			if id == "" {
				id = fmt.Sprintf("call_%d", callN)
			}
			name := tc.Function.Name
			args := tc.Function.Arguments
			// Some models send the arguments as a JSON string.
			var s string
			if json.Unmarshal(args, &s) == nil {
				args = json.RawMessage(s)
			}
			emit(localagent.Event{Type: "tool_call", CallID: id, Tool: name, Input: args})
			out, isErr := "", false
			if t, ok := tools[name]; ok {
				out, isErr = t.run(ctx, args)
			} else {
				out, isErr = "strumento sconosciuto: "+name, true
			}
			status := "completed"
			if isErr {
				status = "failed"
			}
			res, _ := json.Marshal(out)
			emit(localagent.Event{Type: "tool_result", CallID: id, Tool: name, Status: status, Result: res})
			msgs = append(msgs, Message{Role: "tool", ToolName: name, ToolCallID: id, Content: out})
			if ctx.Err() != nil {
				return "", msgs, ctx.Err()
			}
		}
	}
	return "", msgs, errors.New("the agent took too many steps without answering")
}

// chatOnce asks the model for its next message.
func chatOnce(ctx context.Context, model string, msgs []Message, tools []map[string]any, numCtx int) (Message, error) {
	body, _ := json.Marshal(map[string]any{"model": model, "messages": msgs, "tools": tools, "stream": false,
		"options": map[string]any{"num_ctx": numCtx}, "keep_alive": "30m"})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, BaseURL()+"/api/chat", bytes.NewReader(body))
	if err != nil {
		return Message{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return Message{}, fmt.Errorf("Ollama does not answer: %w", err)
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(res.Body, 64<<20))
	var r struct {
		Message Message `json:"message"`
		Error   string  `json:"error"`
	}
	_ = json.Unmarshal(raw, &r)
	if res.StatusCode >= 300 || r.Error != "" {
		msg := r.Error
		if msg == "" {
			msg = strings.TrimSpace(string(raw))
		}
		if strings.Contains(msg, "does not support tools") {
			msg += " (scegli un modello che supporta gli strumenti, per esempio qwen3)"
		}
		return Message{}, errors.New("Ollama: " + msg)
	}
	r.Message.Role = "assistant"
	return r.Message, nil
}

// contextFor is the window to ask for: the model's own, at most defaultCtx.
func contextFor(ctx context.Context, model string) int {
	info, err := Show(ctx, model)
	if err != nil || info.Context <= 0 {
		return defaultCtx
	}
	return min(info.Context, defaultCtx)
}
