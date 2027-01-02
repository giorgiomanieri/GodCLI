package server

import (
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/giorgiomanieri/godcli/internal/coda"
	"github.com/giorgiomanieri/godcli/internal/agentcfg"
	"github.com/giorgiomanieri/godcli/internal/chat"
	"github.com/giorgiomanieri/godcli/internal/cursor"
	"github.com/giorgiomanieri/godcli/internal/llmapi"
	"github.com/giorgiomanieri/godcli/internal/mcpsessions"
	"github.com/giorgiomanieri/godcli/internal/ollama"
	"github.com/giorgiomanieri/godcli/internal/opencode"
)

// registerMore registers the routes of the providers block (Cursor, OpenCode,
// plugins, sessions MCP) and starts its services.
func registerMore(mux *http.ServeMux, a *authRoutes, d Deps) {
	registerSessionsMCP(mux, a, d)
	registerPlugins(mux, a, d)
	registerLocalAgentRuns(mux, a)
	registerSystemLoad(mux, a)
	registerOllama(mux, a)
	registerLLMAPI(mux, a, d.DataDir)
	if d.DataDir == "" || d.Chat == nil || d.Catalog == nil {
		return
	}
	startProviders(d)
	registerMessages(mux, a, d.Chat)
	registerQuestionImages(mux, a, d.Chat, d.Catalog.Path)
	// Each Claude session learns the work-queue rules of its project (docs/EXTRAS.md)
	// and to name the image a question is about (question_images_routes.go).
	// The skill creator's chat has its own instructions, and no work queue.
	creator := agentcfg.CreatorDir(d.DataDir)
	d.Chat.SetSystemPrompt(func(cwd, sessionID, name string) string {
		if strings.EqualFold(filepath.Dir(filepath.Clean(cwd)), creator) {
			return ""
		}
		return sessionPrompt(cwd, sessionID, name)
	})
	d.Chat.SetCodexPrompt(func(cwd, sessionID, name string) string {
		if strings.EqualFold(filepath.Dir(filepath.Clean(cwd)), creator) {
			return ""
		}
		rules := withCodexSessions(coda.CodexRules(cwd, sessionID, name)) + codexAudioRules
		if mcpsessions.BrowserOn() {
			rules += codexBrowserRules
		}
		return rules
	})
	if exe, err := os.Executable(); err == nil {
		if path, err := mcpsessions.WriteClaudeConfig(d.DataDir, exe); err == nil {
			d.Chat.SetMCP(chat.MCPLaunch{ClaudeConfig: path, CodexConfig: mcpsessions.CodexConfig(exe)})
		} else {
			log.Printf("sessions MCP: %v", err)
		}
	}
}

// startProviders makes Cursor and OpenCode chat agents and mirrors their history.
func startProviders(d Deps) {
	home, err := os.UserHomeDir()
	if err != nil {
		return
	}
	d.Catalog.SetMirrors(filepath.Join(d.DataDir, "mirrors"))
	cur := cursor.New(home, d.DB, d.Catalog)
	oc := opencode.New(opencode.DefaultDBPath(home), d.DB, d.Catalog)
	d.Chat.RegisterProvider(cursor.Name, cur)
	d.Chat.RegisterProvider(opencode.Name, oc)
	d.Chat.RegisterProvider(ollama.Name, ollama.New(d.Catalog))
	d.Chat.RegisterProvider(llmapi.Name, llmapi.NewProvider(d.Catalog))
	if d.Ctx != nil {
		go cur.Run(d.Ctx, 20*time.Second)
		go oc.Run(d.Ctx, 20*time.Second)
	}
}

// codexBrowserRules send Codex to GodCLI's browser: it has one of its own, which here cannot reach the person's Chrome.
const codexBrowserRules = "\n\n# Browser\nTo open or use web pages, use the tools of the MCP server godcli_browser, starting with browser_create_session: " +
	"with chrome true for the user's own Chrome (their accounts, a shared link, a tab they have open; it opens Chrome by itself when closed), without it for any other page. " +
	"Do not use another browser tool or plugin, and do not start Chrome from the shell: they cannot reach the user's Chrome here. " +
	"If it answers CHROME_NOT_CONNECTED, tell the user to load the extension from GodCLI's Settings, Browser."

// codexAudioRules tell Codex it can listen: it loads MCP tools only when it looks for them, and
// without this it tries the shell first.
const codexAudioRules = "\n\n# Audio\nTo hear an audio or video file, attachments included, or what this computer is playing (a program you run, for example), " +
	"use the tools listen_audio_file and listen_pc_audio of the MCP server godcli_sessions at once: do not read the bytes or look for libraries. " +
	"If your model takes no audio, say so instead of guessing."
