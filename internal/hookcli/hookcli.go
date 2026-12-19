// Package hookcli is what runs when Claude Code calls "godcli hook": it hands
// the hook's input to the GodCLI server that started this Claude, and prints
// the server's decision for a permission request.
//
// It never decides on its own: with no server (not a GodCLI terminal, server
// gone, timeout, any error) it prints nothing, and Claude Code asks in its own
// terminal as usual.
package hookcli

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"time"
)

// Environment variables GodCLI sets on the terminals it starts.
const (
	EnvURL        = "GODCLI_HOOK_URL"
	EnvToken      = "GODCLI_HOOK_TOKEN"
	EnvTerminalID = "GODCLI_TERMINAL_ID"
	// TokenHeader carries the hook token: the hook routes accept nothing else.
	TokenHeader = "X-GodCLI-Hook-Token"
)

// PermissionTimeout is just under the hook timeout GodCLI installs (a day), so
// the hook gives up before Claude Code kills it.
const PermissionTimeout = 24*time.Hour - 10*time.Second

// Run reads the hook input from stdin and writes the answer to stdout.
func Run(stdin io.Reader, stdout io.Writer, getenv func(string) string) {
	base, token := getenv(EnvURL), getenv(EnvToken)
	if base == "" || token == "" {
		return
	}
	raw, err := io.ReadAll(io.LimitReader(stdin, 8<<20))
	if err != nil {
		return
	}
	var input map[string]any
	if json.Unmarshal(raw, &input) != nil {
		return
	}
	event, _ := input["hook_event_name"].(string)
	if event == "" {
		return
	}
	input["godcli_terminal_id"] = getenv(EnvTerminalID)
	timeout := 3 * time.Second
	if event == "PermissionRequest" {
		timeout = PermissionTimeout
	} else {
		// Only what the server reads: tool inputs and outputs can be large.
		delete(input, "tool_response")
	}
	body, _ := json.Marshal(input)
	req, err := http.NewRequest(http.MethodPost, base+"/api/hooks/"+event, bytes.NewReader(body))
	if err != nil {
		return
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(TokenHeader, token)
	res, err := (&http.Client{Timeout: timeout}).Do(req)
	if err != nil {
		return
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return
	}
	out, _ := io.ReadAll(io.LimitReader(res.Body, 8<<20))
	if len(bytes.TrimSpace(out)) > 0 {
		stdout.Write(out)
	}
}

// Main is the entry point of "godcli hook".
func Main() {
	Run(os.Stdin, os.Stdout, os.Getenv)
}
