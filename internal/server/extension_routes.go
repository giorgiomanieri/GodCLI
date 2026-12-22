package server

import (
	"log"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/coder/websocket"

	"github.com/giorgiomanieri/godcli/internal/chromeext"
)

// extensionPath takes the connection of GodCLI's Chrome extension (package chromeext). Being
// under /api/hooks, neither the tunnel nor a phone reaches it.
const extensionPath = "/api/hooks/extension"

// panelPath takes the connections of the extension's side panel, a chat (panel.go).
const panelPath = extensionPath + "/panel"

// fromExtension reports whether a request is a connection of the extension: a web page cannot
// give itself this origin.
func fromExtension(r *http.Request) bool {
	return r.Method == http.MethodGet && (r.URL.Path == extensionPath || r.URL.Path == panelPath) && r.Header.Get("Origin") == chromeext.Origin
}

type extensionStatus struct {
	// Connected: the person's Chrome is open with the extension in it.
	Connected bool `json:"connected"`
	Installed bool `json:"installed"`
	// Path is the folder Chrome loads the extension from.
	Path string `json:"path"`
}

func (b *browserRoutes) extension() extensionStatus {
	return extensionStatus{Connected: b.mgr.Bridge.Connected(), Installed: chromeext.Installed(b.dataDir), Path: chromeext.Dir(b.dataDir)}
}

// installExtension writes the extension in its folder, for the person to load it in Chrome.
func (b *browserRoutes) installExtension(w http.ResponseWriter, _ *http.Request) {
	if err := chromeext.Install(b.dataDir, b.port); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "the extension was not written", "code": "INTERNAL"})
		return
	}
	writeJSON(w, http.StatusOK, b.extension())
}

// refreshExtension updates the files of an extension already written (GodCLI's update).
func (b *browserRoutes) refreshExtension() {
	if b.port == 0 || !chromeext.Installed(b.dataDir) {
		return
	}
	if err := chromeext.Install(b.dataDir, b.port); err != nil {
		log.Printf("chrome extension: %v", err)
	}
}

func (b *browserRoutes) serveExtension(w http.ResponseWriter, r *http.Request) {
	if !isLoopback(r) || !fromExtension(r) {
		writeError(w, http.StatusForbidden, "forbidden")
		return
	}
	// The origin was checked here; the library would want the server's own.
	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
	if err != nil {
		return
	}
	err = b.mgr.Bridge.Serve(r.Context(), conn, chromeext.Token(b.dataDir))
	_ = conn.Close(websocket.StatusPolicyViolation, err.Error())
}

func portOfURL(raw string) int {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return 0
	}
	p, _ := strconv.Atoi(u.Port())
	return p
}
