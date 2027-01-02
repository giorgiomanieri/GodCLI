package server

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"net/http"
	"time"
	"unicode/utf8"

	"github.com/giorgiomanieri/godcli/internal/browser"
	"github.com/giorgiomanieri/godcli/internal/hookcli"
	"github.com/giorgiomanieri/godcli/internal/mcpbrowser"
)

// browserHookPath takes the calls of "godcli mcp-browser": only programs on this
// computer holding the hook token get in (the tunnel's gate never lets /api/hooks through).
const browserHookPath = mcpbrowser.Path

const (
	browserMaxText   = 100_000
	browserMaxFields = 50
)

type browserTool func(ctx context.Context, owner string, args json.RawMessage) (mcpbrowser.Reply, error)

func (b *browserRoutes) tools() map[string]browserTool {
	return map[string]browserTool{
		"browser_create_session":  b.toolCreate,
		"browser_list_sessions":   b.toolList,
		"browser_snapshot":        b.toolSnapshot,
		"browser_take_screenshot": b.toolScreenshot,
		"browser_navigate":        b.toolNavigate,
		"browser_click":           b.toolClick,
		"browser_type":            b.toolType,
		"browser_fill_form":       b.toolFill,
		"browser_press_key":       b.toolKey,
		"browser_select_option":   b.toolSelect,
		"browser_upload_file":     b.toolUpload,
		"browser_wait_for":        b.toolWait,
		"browser_evaluate":        b.toolEvaluate,
		"browser_tabs":            b.toolTabs,
		"browser_close_session":   b.toolClose,
	}
}

func (b *browserRoutes) serveMCP(w http.ResponseWriter, r *http.Request) {
	want := ""
	if b.hookToken != nil {
		want = b.hookToken()
	}
	token := r.Header.Get(hookcli.TokenHeader)
	if !isLoopback(r) || token == "" || want == "" || subtle.ConstantTimeCompare([]byte(token), []byte(want)) != 1 {
		writeMCPError(w, mcpErr(http.StatusForbidden, "FORBIDDEN", "forbidden"))
		return
	}
	tool := b.tools()[r.PathValue("tool")]
	if tool == nil {
		writeMCPError(w, mcpErr(http.StatusNotFound, "UNKNOWN_TOOL", "unknown tool"))
		return
	}
	if !b.settings().Enabled {
		writeMCPError(w, mcpErr(http.StatusForbidden, "BROWSER_DISABLED", "the browser is turned off in GodCLI's settings (Settings, Browser)"))
		return
	}
	var body struct {
		TerminalID string          `json:"terminalId"`
		Arguments  json.RawMessage `json:"arguments"`
	}
	if !readJSON(w, r, &body, mcpBodyLimit) {
		return
	}
	owner := "agent"
	if b.sessionOf != nil && body.TerminalID != "" && len(body.TerminalID) <= 128 {
		if p, id, ok := b.sessionOf(body.TerminalID); ok {
			owner = p + " " + id
		}
	}
	reply, err := tool(r.Context(), owner, body.Arguments)
	if err != nil {
		if e, ok := err.(*mcpError); ok {
			writeMCPError(w, e)
			return
		}
		writeBrowserError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, reply)
}

func argsErr(e *mcpError) error {
	if e == nil {
		return nil
	}
	return e
}

func textReply(v any) (mcpbrowser.Reply, error) {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return mcpbrowser.Reply{}, err
	}
	return mcpbrowser.Reply{Text: string(b)}, nil
}

func invalid(msg string) error { return mcpErr(http.StatusBadRequest, "INVALID_ARGUMENTS", msg) }

func (b *browserRoutes) get(id string) (*browser.Session, error) {
	if !browser.ValidID(id) {
		return nil, browser.ErrSessionNotFound
	}
	return b.mgr.Get(id)
}

func tooLong(s string, n int) bool { return utf8.RuneCountInString(s) > n }

func (b *browserRoutes) toolCreate(ctx context.Context, owner string, args json.RawMessage) (mcpbrowser.Reply, error) {
	var a struct {
		ProfileName string `json:"profileName"`
		Chrome      bool   `json:"chrome"`
	}
	if err := argsErr(decodeArgs(args, &a)); err != nil {
		return mcpbrowser.Reply{}, err
	}
	if a.Chrome {
		if a.ProfileName != "" {
			return mcpbrowser.Reply{}, invalid("chrome is the user's own browser: it takes no profileName")
		}
		s, err := b.mgr.CreateChrome(ctx, owner)
		if err != nil {
			return mcpbrowser.Reply{}, err
		}
		in := s.Info()
		return textReply(map[string]any{"sessionId": s.ID, "chrome": true, "tabs": in.Tabs, "url": in.URL, "title": in.Title,
			"next": "Open a page with browser_navigate, then read it with browser_snapshot. To work in a tab the user has open, find it with browser_tabs (list) and select it. The user may be asked about a site: if they do not allow it, do not insist."})
	}
	s, err := b.mgr.Create(ctx, a.ProfileName, owner)
	if err != nil {
		return mcpbrowser.Reply{}, err
	}
	return textReply(map[string]any{"sessionId": s.ID, "profile": s.Profile, "visible": s.Visible,
		"next": "Open a page with browser_navigate, then read it with browser_snapshot."})
}

func (b *browserRoutes) toolList(_ context.Context, _ string, args json.RawMessage) (mcpbrowser.Reply, error) {
	if err := argsErr(decodeArgs(args, &struct{}{})); err != nil {
		return mcpbrowser.Reply{}, err
	}
	return textReply(map[string]any{"sessions": b.mgr.List(), "max": browser.MaxSessions})
}

type sessionArg struct {
	SessionID string `json:"sessionId"`
}

func (b *browserRoutes) toolSnapshot(ctx context.Context, _ string, args json.RawMessage) (mcpbrowser.Reply, error) {
	var a sessionArg
	if err := argsErr(decodeArgs(args, &a)); err != nil {
		return mcpbrowser.Reply{}, err
	}
	s, err := b.get(a.SessionID)
	if err != nil {
		return mcpbrowser.Reply{}, err
	}
	text, err := s.Snapshot(ctx)
	return mcpbrowser.Reply{Text: text}, err
}

func (b *browserRoutes) toolScreenshot(ctx context.Context, _ string, args json.RawMessage) (mcpbrowser.Reply, error) {
	var a sessionArg
	if err := argsErr(decodeArgs(args, &a)); err != nil {
		return mcpbrowser.Reply{}, err
	}
	s, err := b.get(a.SessionID)
	if err != nil {
		return mcpbrowser.Reply{}, err
	}
	f, err := s.Screenshot(ctx)
	if err != nil {
		return mcpbrowser.Reply{}, err
	}
	r, err := textReply(map[string]any{"url": f.URL, "title": f.Title, "width": f.Width, "height": f.Height})
	r.Image = &mcpbrowser.Image{Data: f.Image, MimeType: "image/jpeg"}
	return r, err
}

func (b *browserRoutes) toolNavigate(ctx context.Context, _ string, args json.RawMessage) (mcpbrowser.Reply, error) {
	var a struct {
		SessionID string `json:"sessionId"`
		URL       string `json:"url"`
	}
	if err := argsErr(decodeArgs(args, &a)); err != nil {
		return mcpbrowser.Reply{}, err
	}
	if _, err := browser.CheckURL(a.URL); err != nil {
		return mcpbrowser.Reply{}, err
	}
	s, err := b.get(a.SessionID)
	if err != nil {
		return mcpbrowser.Reply{}, err
	}
	info, err := s.Navigate(ctx, a.URL)
	if err != nil {
		return mcpbrowser.Reply{}, err
	}
	return textReply(info)
}

type targetArgs struct {
	SessionID string `json:"sessionId"`
	Ref       string `json:"ref"`
	Selector  string `json:"selector"`
}

func (t targetArgs) target() browser.Target { return browser.Target{Ref: t.Ref, Selector: t.Selector} }

func (t targetArgs) check() error {
	if tooLong(t.Ref, 32) || tooLong(t.Selector, 2000) {
		return invalid("ref or selector is too long")
	}
	return nil
}

func (b *browserRoutes) toolClick(ctx context.Context, _ string, args json.RawMessage) (mcpbrowser.Reply, error) {
	var a struct {
		targetArgs
		Text string   `json:"text"`
		X    *float64 `json:"x"`
		Y    *float64 `json:"y"`
	}
	if err := argsErr(decodeArgs(args, &a)); err != nil {
		return mcpbrowser.Reply{}, err
	}
	if err := a.check(); err != nil {
		return mcpbrowser.Reply{}, err
	}
	if tooLong(a.Text, 500) {
		return mcpbrowser.Reply{}, invalid("text is too long")
	}
	s, err := b.get(a.SessionID)
	if err != nil {
		return mcpbrowser.Reply{}, err
	}
	t := a.target()
	t.Text = a.Text
	info, err := s.Click(ctx, t, a.X, a.Y)
	if err != nil {
		return mcpbrowser.Reply{}, err
	}
	return textReply(info)
}

func (b *browserRoutes) toolType(ctx context.Context, _ string, args json.RawMessage) (mcpbrowser.Reply, error) {
	var a struct {
		targetArgs
		Text   *string `json:"text"`
		Submit bool    `json:"submit"`
	}
	if err := argsErr(decodeArgs(args, &a)); err != nil {
		return mcpbrowser.Reply{}, err
	}
	if err := a.check(); err != nil {
		return mcpbrowser.Reply{}, err
	}
	if a.Text == nil || tooLong(*a.Text, browserMaxText) {
		return mcpbrowser.Reply{}, invalid("text is required (100 000 characters at most)")
	}
	s, err := b.get(a.SessionID)
	if err != nil {
		return mcpbrowser.Reply{}, err
	}
	info, err := s.Type(ctx, a.target(), *a.Text, a.Submit)
	if err != nil {
		return mcpbrowser.Reply{}, err
	}
	return textReply(info)
}

func (b *browserRoutes) toolFill(ctx context.Context, _ string, args json.RawMessage) (mcpbrowser.Reply, error) {
	var a struct {
		SessionID string `json:"sessionId"`
		Fields    []struct {
			Ref      string  `json:"ref"`
			Selector string  `json:"selector"`
			Value    *string `json:"value"`
		} `json:"fields"`
	}
	if err := argsErr(decodeArgs(args, &a)); err != nil {
		return mcpbrowser.Reply{}, err
	}
	if len(a.Fields) == 0 || len(a.Fields) > browserMaxFields {
		return mcpbrowser.Reply{}, invalid("give 1 to 50 fields")
	}
	fields := make([]browser.Field, 0, len(a.Fields))
	for _, f := range a.Fields {
		t := targetArgs{Ref: f.Ref, Selector: f.Selector}
		if f.Value == nil || tooLong(*f.Value, 10_000) || t.check() != nil || (f.Ref == "" && f.Selector == "") {
			return mcpbrowser.Reply{}, invalid("each field needs ref or selector, and a value (10 000 characters at most)")
		}
		fields = append(fields, browser.Field{Target: t.target(), Value: *f.Value})
	}
	s, err := b.get(a.SessionID)
	if err != nil {
		return mcpbrowser.Reply{}, err
	}
	info, err := s.FillForm(ctx, fields)
	if err != nil {
		return mcpbrowser.Reply{}, err
	}
	return textReply(info)
}

func (b *browserRoutes) toolKey(ctx context.Context, _ string, args json.RawMessage) (mcpbrowser.Reply, error) {
	var a struct {
		SessionID string `json:"sessionId"`
		Key       string `json:"key"`
	}
	if err := argsErr(decodeArgs(args, &a)); err != nil {
		return mcpbrowser.Reply{}, err
	}
	s, err := b.get(a.SessionID)
	if err != nil {
		return mcpbrowser.Reply{}, err
	}
	info, err := s.PressKey(ctx, a.Key)
	if err != nil {
		return mcpbrowser.Reply{}, err
	}
	return textReply(info)
}

func (b *browserRoutes) toolSelect(ctx context.Context, _ string, args json.RawMessage) (mcpbrowser.Reply, error) {
	var a struct {
		targetArgs
		Values []string `json:"values"`
	}
	if err := argsErr(decodeArgs(args, &a)); err != nil {
		return mcpbrowser.Reply{}, err
	}
	if err := a.check(); err != nil {
		return mcpbrowser.Reply{}, err
	}
	if a.Ref == "" && a.Selector == "" {
		return mcpbrowser.Reply{}, invalid("give ref or selector")
	}
	if len(a.Values) == 0 || len(a.Values) > browserMaxFields {
		return mcpbrowser.Reply{}, invalid("give 1 to 50 values")
	}
	for _, v := range a.Values {
		if tooLong(v, 1000) {
			return mcpbrowser.Reply{}, invalid("a value is too long")
		}
	}
	s, err := b.get(a.SessionID)
	if err != nil {
		return mcpbrowser.Reply{}, err
	}
	info, err := s.SelectOption(ctx, a.target(), a.Values)
	if err != nil {
		return mcpbrowser.Reply{}, err
	}
	return textReply(info)
}

func (b *browserRoutes) toolUpload(ctx context.Context, _ string, args json.RawMessage) (mcpbrowser.Reply, error) {
	var a struct {
		targetArgs
		Paths []string `json:"paths"`
	}
	if err := argsErr(decodeArgs(args, &a)); err != nil {
		return mcpbrowser.Reply{}, err
	}
	if err := a.check(); err != nil {
		return mcpbrowser.Reply{}, err
	}
	files, err := browser.CheckUploads(a.Paths, b.dataDir)
	if err != nil {
		return mcpbrowser.Reply{}, err
	}
	s, err := b.get(a.SessionID)
	if err != nil {
		return mcpbrowser.Reply{}, err
	}
	info, err := s.Upload(ctx, a.target(), files)
	if err != nil {
		return mcpbrowser.Reply{}, err
	}
	return textReply(info)
}

func (b *browserRoutes) toolWait(ctx context.Context, _ string, args json.RawMessage) (mcpbrowser.Reply, error) {
	var a struct {
		SessionID string `json:"sessionId"`
		Text      string `json:"text"`
		URL       string `json:"url"`
		TimeoutMs int    `json:"timeoutMs"`
	}
	if err := argsErr(decodeArgs(args, &a)); err != nil {
		return mcpbrowser.Reply{}, err
	}
	if a.TimeoutMs < 0 || a.TimeoutMs > int(browser.MaxWait/time.Millisecond) || tooLong(a.Text, 1000) || tooLong(a.URL, 2000) {
		return mcpbrowser.Reply{}, invalid("timeoutMs is 0 to 30000; text and url are short")
	}
	s, err := b.get(a.SessionID)
	if err != nil {
		return mcpbrowser.Reply{}, err
	}
	info, err := s.WaitFor(ctx, a.Text, a.URL, time.Duration(a.TimeoutMs)*time.Millisecond)
	if err != nil {
		return mcpbrowser.Reply{}, err
	}
	return textReply(info)
}

func (b *browserRoutes) toolEvaluate(ctx context.Context, _ string, args json.RawMessage) (mcpbrowser.Reply, error) {
	var a struct {
		SessionID string `json:"sessionId"`
		Script    string `json:"script"`
	}
	if err := argsErr(decodeArgs(args, &a)); err != nil {
		return mcpbrowser.Reply{}, err
	}
	if a.Script == "" || tooLong(a.Script, browserMaxText) {
		return mcpbrowser.Reply{}, invalid("script is required (100 000 characters at most)")
	}
	s, err := b.get(a.SessionID)
	if err != nil {
		return mcpbrowser.Reply{}, err
	}
	out, err := s.Evaluate(ctx, a.Script)
	if err != nil {
		return mcpbrowser.Reply{}, err
	}
	return textReply(out)
}

func (b *browserRoutes) toolTabs(ctx context.Context, _ string, args json.RawMessage) (mcpbrowser.Reply, error) {
	var a struct {
		SessionID string `json:"sessionId"`
		Action    string `json:"action"`
		Index     int    `json:"index"`
		URL       string `json:"url"`
	}
	if err := argsErr(decodeArgs(args, &a)); err != nil {
		return mcpbrowser.Reply{}, err
	}
	s, err := b.get(a.SessionID)
	if err != nil {
		return mcpbrowser.Reply{}, err
	}
	tabs, err := s.Tabs(ctx, a.Action, a.Index, a.URL)
	if err != nil {
		return mcpbrowser.Reply{}, err
	}
	return textReply(map[string]any{"tabs": tabs})
}

func (b *browserRoutes) toolClose(_ context.Context, _ string, args json.RawMessage) (mcpbrowser.Reply, error) {
	var a sessionArg
	if err := argsErr(decodeArgs(args, &a)); err != nil {
		return mcpbrowser.Reply{}, err
	}
	if !browser.ValidID(a.SessionID) {
		return mcpbrowser.Reply{}, browser.ErrSessionNotFound
	}
	if err := b.mgr.Close(a.SessionID); err != nil {
		return mcpbrowser.Reply{}, err
	}
	return textReply(map[string]any{"closed": a.SessionID})
}
