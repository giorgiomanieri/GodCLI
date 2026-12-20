// Package llmapi runs GodCLI's agent loop on models served by an OpenAI-compatible API
// (DeepSeek, OpenAI, OpenRouter, a local server…): the endpoints the user saves, with their
// keys, and the backend that talks to them.
package llmapi

import (
	"bufio"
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

// Next asks the model for its next message. The answer is streamed: a long reasoning keeps
// the connection busy, where a silent request is cut by the server or a proxy. A dropped
// connection before any text is retried.
func (b *Backend) Next(ctx context.Context, msgs []Message, tools []map[string]any) (Message, error) {
	body := map[string]any{"model": b.model, "messages": toAPI(msgs), "stream": true}
	if len(tools) > 0 {
		body["tools"] = tools
	}
	var lastErr error
	for attempt := 0; attempt < 3; attempt++ {
		if attempt > 0 {
			select {
			case <-ctx.Done():
				return Message{}, ctx.Err()
			case <-time.After(time.Duration(attempt) * 3 * time.Second):
			}
		}
		m, retry, err := b.stream(ctx, body)
		if err == nil {
			return m, nil
		}
		lastErr = err
		if !retry || ctx.Err() != nil {
			break
		}
	}
	return Message{}, lastErr
}

type streamCall struct {
	Index    int    `json:"index"`
	ID       string `json:"id"`
	Function struct {
		Name      string `json:"name"`
		Arguments string `json:"arguments"`
	} `json:"function"`
}

// stream runs one request; retry says whether it failed on the network, with nothing received.
func (b *Backend) stream(ctx context.Context, body map[string]any) (Message, bool, error) {
	raw, _ := json.Marshal(body)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, b.ep.BaseURL+"/chat/completions", bytes.NewReader(raw))
	if err != nil {
		return Message{}, false, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "text/event-stream")
	if k := b.ep.key(); k != "" {
		req.Header.Set("Authorization", "Bearer "+k)
	}
	res, err := streamClient.Do(req)
	if err != nil {
		return Message{}, true, fmt.Errorf("%s does not answer: %w", b.ep.Name, err)
	}
	defer res.Body.Close()
	if res.StatusCode >= 300 {
		data, _ := io.ReadAll(io.LimitReader(res.Body, 1<<20))
		retry := res.StatusCode == 429 || res.StatusCode >= 500
		return Message{}, retry, apiError(b.ep.Name, res.StatusCode, data)
	}
	// A server that ignores stream answers with one JSON object.
	if !strings.Contains(res.Header.Get("Content-Type"), "event-stream") {
		data, _ := io.ReadAll(io.LimitReader(res.Body, 64<<20))
		var r struct {
			Choices []struct {
				Message apiMessage `json:"message"`
			} `json:"choices"`
		}
		if err := json.Unmarshal(data, &r); err != nil || len(r.Choices) == 0 {
			return Message{}, false, fmt.Errorf("%s: unreadable answer", b.ep.Name)
		}
		return fromAPI(r.Choices[0].Message), false, nil
	}
	var content, reasoning strings.Builder
	var calls []*streamCall
	got := false
	sc := bufio.NewScanner(res.Body)
	sc.Buffer(make([]byte, 64<<10), 16<<20)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		data := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if data == "[DONE]" {
			break
		}
		var chunk struct {
			Choices []struct {
				Delta struct {
					Content          string       `json:"content"`
					ReasoningContent string       `json:"reasoning_content"`
					Reasoning        string       `json:"reasoning"`
					ToolCalls        []streamCall `json:"tool_calls"`
				} `json:"delta"`
			} `json:"choices"`
			Error json.RawMessage `json:"error"`
		}
		if json.Unmarshal([]byte(data), &chunk) != nil {
			continue
		}
		if len(chunk.Error) > 0 && string(chunk.Error) != "null" {
			return Message{}, false, apiError(b.ep.Name, 200, []byte(`{"error":`+string(chunk.Error)+`}`))
		}
		for _, c := range chunk.Choices {
			got = true
			d := c.Delta
			content.WriteString(d.Content)
			reasoning.WriteString(d.ReasoningContent)
			reasoning.WriteString(d.Reasoning)
			for _, tc := range d.ToolCalls {
				for len(calls) <= tc.Index {
					calls = append(calls, &streamCall{})
				}
				cur := calls[tc.Index]
				if tc.ID != "" {
					cur.ID = tc.ID
				}
				cur.Function.Name += tc.Function.Name
				cur.Function.Arguments += tc.Function.Arguments
			}
		}
	}
	if err := sc.Err(); err != nil {
		return Message{}, !got, fmt.Errorf("%s: the answer broke off: %w", b.ep.Name, err)
	}
	if !got {
		return Message{}, true, fmt.Errorf("%s: empty answer", b.ep.Name)
	}
	am := apiMessage{ReasoningContent: reasoning.String()}
	text := content.String()
	am.Content = &text
	for _, c := range calls {
		if c.Function.Name == "" {
			continue
		}
		var ac apiCall
		ac.ID, ac.Type, ac.Function.Name, ac.Function.Arguments = c.ID, "function", c.Function.Name, c.Function.Arguments
		am.ToolCalls = append(am.ToolCalls, ac)
	}
	return fromAPI(am), false, nil
}

// streamClient has no overall timeout (a turn's context bounds it), only one for the headers.
var streamClient = &http.Client{Transport: &http.Transport{
	Proxy:                 http.ProxyFromEnvironment,
	ResponseHeaderTimeout: 10 * time.Minute,
	IdleConnTimeout:       30 * time.Second,
	ForceAttemptHTTP2:     true,
}}

// fromAPI turns an API message into the loop's.
func fromAPI(am apiMessage) Message {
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
	return m
}

// apiError reads an API error body.
func apiError(name string, status int, raw []byte) error {
	var r struct {
		Error json.RawMessage `json:"error"`
	}
	msg := strings.TrimSpace(string(raw))
	if json.Unmarshal(raw, &r) == nil && len(r.Error) > 0 {
		var str string
		var o struct{ Message string }
		if json.Unmarshal(r.Error, &str) == nil {
			msg = str
		} else if json.Unmarshal(r.Error, &o) == nil && o.Message != "" {
			msg = o.Message
		}
	}
	if len(msg) > 600 {
		msg = msg[:600] + "…"
	}
	return fmt.Errorf("%s: %s (HTTP %d)", name, msg, status)
}
