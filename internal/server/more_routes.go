package server

import (
	"log"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/giorgiomanieri/godcli/internal/chat"
	"github.com/giorgiomanieri/godcli/internal/cursor"
	"github.com/giorgiomanieri/godcli/internal/llmapi"
	"github.com/giorgiomanieri/godcli/internal/mcpsessions"
	"github.com/giorgiomanieri/godcli/internal/ollama"
	"github.com/giorgiomanieri/godcli/internal/opencode"
	"github.com/giorgiomanieri/godcli/internal/strata"
)

// registerMore registers the routes of the providers block (Cursor, OpenCode,
// plugins, sessions MCP) and starts its services.
func registerMore(mux *http.ServeMux, a *authRoutes, d Deps) {
	registerSessionsMCP(mux, a, d)
	registerPlugins(mux, a, d)
	registerStrata(mux, a)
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
	d.Chat.SetSystemPrompt(sessionPrompt)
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
	d.Chat.RegisterProvider(strata.Name, strata.New(d.Catalog))
	d.Chat.RegisterProvider(ollama.Name, ollama.New(d.Catalog))
	d.Chat.RegisterProvider(llmapi.Name, llmapi.NewProvider(d.Catalog))
	if d.Ctx != nil {
		go cur.Run(d.Ctx, 20*time.Second)
		go oc.Run(d.Ctx, 20*time.Second)
	}
}
