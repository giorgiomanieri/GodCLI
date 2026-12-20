package server

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/giorgiomanieri/godcli/internal/gitcli"
	"github.com/giorgiomanieri/godcli/internal/terminals"
)

// teleport brings a Claude Code cloud session to dir, a checkout of its repository, in a
// terminal: with a target that session, without one Claude's own list to choose from.
// Once there it is an ordinary local session, and GodCLI lists it.
func (t *terminalRoutes) teleport(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Target string `json:"target"`
		Dir    string `json:"dir"`
		Cols   uint16 `json:"cols"`
		Rows   uint16 `json:"rows"`
	}
	if !readJSON(w, r, &body, 4096) {
		return
	}
	target := strings.TrimSpace(body.Target)
	if target != "" && !terminals.ValidCloudTarget(target) {
		writeCoded(w, http.StatusBadRequest, "INVALID_CLOUD_SESSION", "Paste a claude.ai/code link or a cloud session id.")
		return
	}
	dir := strings.TrimSpace(body.Dir)
	if info, err := os.Stat(dir); dir == "" || !filepath.IsAbs(dir) || err != nil || !info.IsDir() {
		writeCoded(w, http.StatusBadRequest, "INVALID_PATH", "Choose the folder of the session's repository.")
		return
	}
	term, err := t.mgr.Start(terminals.Request{Kind: terminals.Claude, Dir: dir, Teleport: target, TeleportPick: target == "", Cols: body.Cols, Rows: body.Rows})
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, info(term))
}

// cloudSend queues a message in a cloud session (claude -p --cloud): Claude does not wait
// for the answer, which is read on claude.ai/code.
func (t *terminalRoutes) cloudSend(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Target string `json:"target"`
		Text   string `json:"text"`
	}
	if !readJSON(w, r, &body, 64<<10) {
		return
	}
	target, text := strings.TrimSpace(body.Target), strings.TrimSpace(body.Text)
	if !terminals.ValidCloudTarget(target) {
		writeCoded(w, http.StatusBadRequest, "INVALID_CLOUD_SESSION", "Paste a claude.ai/code link or a cloud session id.")
		return
	}
	if text == "" {
		writeCoded(w, http.StatusBadRequest, "EMPTY_MESSAGE", "Write the message.")
		return
	}
	claude, err := exec.LookPath("claude")
	if err != nil {
		writeError(w, http.StatusBadRequest, "Claude Code is not installed")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 90*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, claude, "-p", text, "--cloud", target, "--output-format", "json")
	cmd.Dir, _ = os.UserHomeDir()
	gitcli.HideWindow(cmd)
	out, _ := cmd.Output()
	var res struct {
		OK        bool   `json:"ok"`
		SessionID string `json:"session_id"`
		URL       string `json:"url"`
		Error     string `json:"error"`
	}
	line := strings.TrimSpace(string(out))
	if i := strings.Index(line, "{"); i >= 0 {
		line = line[i:]
	}
	if json.Unmarshal([]byte(line), &res) != nil {
		writeError(w, http.StatusBadGateway, "Claude did not answer: is this computer signed in to claude.ai?")
		return
	}
	if !res.OK {
		writeCoded(w, http.StatusBadRequest, "CLOUD_SEND_FAILED", res.Error)
		return
	}
	if res.URL == "" && res.SessionID != "" {
		res.URL = "https://claude.ai/code/" + res.SessionID
	}
	writeJSON(w, http.StatusOK, map[string]string{"sessionId": res.SessionID, "url": res.URL})
}
