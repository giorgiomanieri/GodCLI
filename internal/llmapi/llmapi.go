// Package llmapi runs GodCLI's agent loop on models served by an OpenAI-compatible API
// (DeepSeek, OpenAI, OpenRouter, a local server…): the endpoints the user saves, with their
// keys, and the backend that talks to them.
package llmapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/giorgiomanieri/godcli/internal/ollama"
)

// Name is the chat provider of API models.
const Name = "api"

// Endpoint is one saved API: where it is, how to authenticate and the models it offers.
type Endpoint struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	BaseURL string `json:"baseUrl"`
	// Key is the API key; KeyEnv, when set, names the environment variable that holds it instead.
	Key    string   `json:"key,omitempty"`
	KeyEnv string   `json:"keyEnv,omitempty"`
	Models []string `json:"models"`
}

// Public is an endpoint as the web page sees it: never the key itself.
type Public struct {
	ID      string   `json:"id"`
	Name    string   `json:"name"`
	BaseURL string   `json:"baseUrl"`
	HasKey  bool     `json:"hasKey"`
	KeyEnv  string   `json:"keyEnv,omitempty"`
	Models  []string `json:"models"`
}

// Preset is a known API the settings offer to fill in.
type Preset struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	BaseURL string `json:"baseUrl"`
}

// Presets are the APIs the settings know by name.
var Presets = []Preset{
	{"deepseek", "DeepSeek", "https://api.deepseek.com"},
	{"openai", "OpenAI", "https://api.openai.com/v1"},
	{"openrouter", "OpenRouter", "https://openrouter.ai/api/v1"},
	{"mistral", "Mistral", "https://api.mistral.ai/v1"},
	{"groq", "Groq", "https://api.groq.com/openai/v1"},
	{"ollama", "Ollama (OpenAI)", "http://127.0.0.1:11434/v1"},
}

var (
	mu   sync.Mutex
	path string // the store file; "" until Init
)

// Init sets the folder the endpoints are saved in (GodCLI's data folder).
func Init(dataDir string) {
	mu.Lock()
	defer mu.Unlock()
	path = filepath.Join(dataDir, "api-endpoints.json")
}

func load() ([]Endpoint, error) {
	if path == "" {
		return nil, errors.New("API endpoints are not set up")
	}
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return []Endpoint{}, nil
	}
	if err != nil {
		return nil, err
	}
	var list []Endpoint
	if err := json.Unmarshal(raw, &list); err != nil {
		return nil, err
	}
	return list, nil
}

func save(list []Endpoint) error {
	raw, _ := json.MarshalIndent(list, "", "  ")
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// Endpoints lists the saved endpoints.
func Endpoints() ([]Endpoint, error) {
	mu.Lock()
	defer mu.Unlock()
	return load()
}

// PublicList is Endpoints without the keys.
func PublicList() ([]Public, error) {
	list, err := Endpoints()
	if err != nil {
		return nil, err
	}
	out := make([]Public, 0, len(list))
	for _, e := range list {
		out = append(out, Public{ID: e.ID, Name: e.Name, BaseURL: e.BaseURL, HasKey: e.Key != "", KeyEnv: e.KeyEnv, Models: e.Models})
	}
	return out, nil
}

var validID = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,31}$`)
var validEnv = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,63}$`)

// Change is what a save sets; a nil field keeps the saved value.
type Change struct {
	Name    *string   `json:"name"`
	BaseURL *string   `json:"baseUrl"`
	Key     *string   `json:"key"`
	KeyEnv  *string   `json:"keyEnv"`
	Models  *[]string `json:"models"`
}

func cleanModels(ms []string) []string {
	seen := map[string]bool{}
	out := []string{}
	for _, m := range ms {
		m = strings.TrimSpace(m)
		if m != "" && !seen[m] && len(m) <= 200 {
			seen[m] = true
			out = append(out, m)
		}
	}
	return out
}

// Save creates or changes the endpoint id.
func Save(id string, c Change) (Endpoint, error) {
	if !validID.MatchString(id) {
		return Endpoint{}, errors.New("the id takes lowercase letters, digits and dashes (at most 32)")
	}
	mu.Lock()
	defer mu.Unlock()
	list, err := load()
	if err != nil {
		return Endpoint{}, err
	}
	i := -1
	for j := range list {
		if list[j].ID == id {
			i = j
		}
	}
	if i < 0 {
		list = append(list, Endpoint{ID: id, Name: id, Models: []string{}})
		i = len(list) - 1
	}
	e := &list[i]
	if c.Name != nil {
		if n := strings.TrimSpace(*c.Name); n != "" {
			e.Name = n
		}
	}
	if c.BaseURL != nil {
		u, err := url.Parse(strings.TrimRight(strings.TrimSpace(*c.BaseURL), "/"))
		if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
			return Endpoint{}, errors.New("the address must be an http or https URL")
		}
		e.BaseURL = u.String()
	}
	if c.Key != nil {
		e.Key = strings.TrimSpace(*c.Key)
	}
	if c.KeyEnv != nil {
		env := strings.TrimSpace(*c.KeyEnv)
		if env != "" && !validEnv.MatchString(env) {
			return Endpoint{}, errors.New("invalid environment variable name")
		}
		e.KeyEnv = env
	}
	if c.Models != nil {
		e.Models = cleanModels(*c.Models)
	}
	if e.BaseURL == "" {
		return Endpoint{}, errors.New("the address is missing")
	}
	return *e, save(list)
}

// Delete removes the endpoint id.
func Delete(id string) error {
	mu.Lock()
	defer mu.Unlock()
	list, err := load()
	if err != nil {
		return err
	}
	out := list[:0]
	for _, e := range list {
		if e.ID != id {
			out = append(out, e)
		}
	}
	return save(out)
}

func find(id string) (Endpoint, error) {
	list, err := Endpoints()
	if err != nil {
		return Endpoint{}, err
	}
	for _, e := range list {
		if e.ID == id {
			return e, nil
		}
	}
	return Endpoint{}, fmt.Errorf("no API endpoint %q: add it in Settings, Agents, API", id)
}

func (e Endpoint) key() string {
	if e.KeyEnv != "" {
		if v := os.Getenv(e.KeyEnv); v != "" {
			return v
		}
	}
	return e.Key
}

var client = &http.Client{Timeout: 15 * time.Minute}

func (e Endpoint) do(ctx context.Context, method, p string, body any, out any) error {
	var rd io.Reader
	if body != nil {
		raw, _ := json.Marshal(body)
		rd = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, e.BaseURL+p, rd)
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	if k := e.key(); k != "" {
		req.Header.Set("Authorization", "Bearer "+k)
	}
	res, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("%s does not answer: %w", e.Name, err)
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(res.Body, 64<<20))
	if res.StatusCode >= 300 {
		var r struct {
			Error json.RawMessage `json:"error"`
		}
		msg := strings.TrimSpace(string(raw))
		if json.Unmarshal(raw, &r) == nil && len(r.Error) > 0 {
			var s string
			var o struct{ Message string }
			if json.Unmarshal(r.Error, &s) == nil {
				msg = s
			} else if json.Unmarshal(r.Error, &o) == nil && o.Message != "" {
				msg = o.Message
			}
		}
		if len(msg) > 600 {
			msg = msg[:600] + "…"
		}
		return fmt.Errorf("%s: %s (HTTP %d)", e.Name, msg, res.StatusCode)
	}
	if err := json.Unmarshal(raw, out); err != nil {
		return fmt.Errorf("%s: unreadable answer: %w", e.Name, err)
	}
	return nil
}

// FetchModels asks the endpoint for its models (GET /models), saves and returns them.
func FetchModels(ctx context.Context, id string) ([]string, error) {
	e, err := find(id)
	if err != nil {
		return nil, err
	}
	var r struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err := e.do(ctx, http.MethodGet, "/models", nil, &r); err != nil {
		return nil, err
	}
	var ms []string
	for _, d := range r.Data {
		ms = append(ms, d.ID)
	}
	sort.Strings(ms)
	ms = cleanModels(ms)
	if _, err := Save(id, Change{Models: &ms}); err != nil {
		return nil, err
	}
	return ms, nil
}

// Model is one model of one endpoint, as pickers show it.
type Model struct {
	ID       string // "<endpoint>/<model>"
	Label    string
	Endpoint string
}

// Models lists the models of every endpoint.
func Models() []Model {
	list, _ := Endpoints()
	var out []Model
	for _, e := range list {
		for _, m := range e.Models {
			out = append(out, Model{ID: e.ID + "/" + m, Label: m + " · " + e.Name, Endpoint: e.ID})
		}
	}
	return out
}

// Resolve splits "<endpoint>/<model>" and returns the backend for it.
func Resolve(id string) (ollama.Backend, error) {
	ep, model, ok := strings.Cut(id, "/")
	if !ok || model == "" {
		return nil, fmt.Errorf("an API model is written endpoint/model, not %q", id)
	}
	e, err := find(ep)
	if err != nil {
		return nil, err
	}
	if e.key() == "" && !strings.HasPrefix(e.BaseURL, "http://127.0.0.1") && !strings.HasPrefix(e.BaseURL, "http://localhost") {
		return nil, fmt.Errorf("%s has no API key: set it in Settings, Agents, API", e.Name)
	}
	return &Backend{ep: e, model: model}, nil
}

// DefaultModel is the first model of the first endpoint.
func DefaultModel() (string, error) {
	if ms := Models(); len(ms) > 0 {
		return ms[0].ID, nil
	}
	return "", errors.New("no API model is set up: add an endpoint in Settings, Agents, API")
}

// Backend is one model of one endpoint, asked through /chat/completions.
type Backend struct {
	ep    Endpoint
	model string
}

type apiCall struct {
	ID       string `json:"id"`
	Type     string `json:"type"`
	Function struct {
		Name      string `json:"name"`
		Arguments string `json:"arguments"`
	} `json:"function"`
}

type apiMessage struct {
	Role             string    `json:"role"`
	Content          *string   `json:"content"`
	ReasoningContent string    `json:"reasoning_content,omitempty"`
	Reasoning        string    `json:"reasoning,omitempty"`
	ToolCalls        []apiCall `json:"tool_calls,omitempty"`
	ToolCallID       string    `json:"tool_call_id,omitempty"`
}

// toAPI writes the conversation as /chat/completions takes it. The model's reasoning goes back
// only on the messages of the turn in progress (after the last user message): DeepSeek needs it
// there while the model calls tools, and the APIs that never sent it never get it.
func toAPI(msgs []Message) []apiMessage {
	lastUser := -1
	for i, m := range msgs {
		if m.Role == "user" {
			lastUser = i
		}
	}
	out := make([]apiMessage, 0, len(msgs))
	for i, m := range msgs {
		content := m.Content
		a := apiMessage{Role: m.Role, Content: &content, ToolCallID: m.ToolCallID}
		if m.Role == "assistant" {
			if i > lastUser && m.Thinking != "" {
				a.ReasoningContent = m.Thinking
			}
			for _, tc := range m.ToolCalls {
				var c apiCall
				c.ID, c.Type, c.Function.Name = tc.ID, "function", tc.Function.Name
				args := tc.Function.Arguments
				var s string
				if json.Unmarshal(args, &s) == nil {
					c.Function.Arguments = s
				} else if len(args) > 0 {
					c.Function.Arguments = string(args)
				} else {
					c.Function.Arguments = "{}"
				}
				a.ToolCalls = append(a.ToolCalls, c)
			}
			if len(a.ToolCalls) > 0 && content == "" {
				a.Content = nil
			}
		}
		out = append(out, a)
	}
	return out
}

// Message is the agent loop's message type.
type Message = ollama.Message

// Next asks the model for its next message.
func (b *Backend) Next(ctx context.Context, msgs []Message, tools []map[string]any) (Message, error) {
	body := map[string]any{"model": b.model, "messages": toAPI(msgs), "stream": false}
	if len(tools) > 0 {
		body["tools"] = tools
	}
	var r struct {
		Choices []struct {
			Message      apiMessage `json:"message"`
			FinishReason string     `json:"finish_reason"`
		} `json:"choices"`
	}
	if err := b.ep.do(ctx, http.MethodPost, "/chat/completions", body, &r); err != nil {
		return Message{}, err
	}
	if len(r.Choices) == 0 {
		return Message{}, fmt.Errorf("%s: the answer has no message", b.ep.Name)
	}
	am := r.Choices[0].Message
	m := Message{Role: "assistant", Thinking: am.ReasoningContent}
	if m.Thinking == "" {
		m.Thinking = am.Reasoning
	}
	if am.Content != nil {
		m.Content = *am.Content
	}
	for _, c := range am.ToolCalls {
		var tc ollama.ToolCall
		tc.ID, tc.Function.Name = c.ID, c.Function.Name
		args := strings.TrimSpace(c.Function.Arguments)
		if args == "" || !json.Valid([]byte(args)) {
			args = "{}"
		}
		tc.Function.Arguments = json.RawMessage(args)
		m.ToolCalls = append(m.ToolCalls, tc)
	}
	return m, nil
}
