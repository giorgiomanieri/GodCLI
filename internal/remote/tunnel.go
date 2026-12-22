package remote

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Error is a refusal the routes answer with its status and code.
type Error struct {
	Status  int
	Code    string
	Message string
}

func (e *Error) Error() string { return e.Message }

// AsError returns the refusal inside err, if it is one.
func AsError(err error) (*Error, bool) {
	var e *Error
	ok := errors.As(err, &e)
	return e, ok
}

// Status is how far this computer is from being reachable: the states before
// "off" are what is still missing, "connecting" is on but not reachable yet.
type Status struct {
	State            string `json:"state"`
	Hostname         string `json:"hostname,omitempty"`
	ActionURL        string `json:"actionUrl,omitempty"`
	CanInstall       bool   `json:"canInstall"`
	IsInstalling     bool   `json:"isInstalling"`
	HasInstallFailed bool   `json:"hasInstallFailed"`
	LastError        string `json:"lastError,omitempty"`
}

// state is what GodCLI remembers of its tunnel.
type state struct {
	Hostname      string `json:"hostname,omitempty"`
	TunnelID      string `json:"tunnelId,omitempty"`
	CertPath      string `json:"certPath,omitempty"`
	Enabled       bool   `json:"isEnabled,omitempty"`
	UsesOwnSignIn bool   `json:"usesOwnSignIn,omitempty"`
}

const (
	commandTimeout = time.Minute
	installTimeout = 15 * time.Minute
	signInTimeout  = 15 * time.Minute
)

var (
	signInPage = regexp.MustCompile(`https://dash\.cloudflare\.com/argotunnel[^\s"']*`)
	tunnelID   = regexp.MustCompile(`(?i)[0-9a-f]{8}-(?:[0-9a-f]{4}-){3}[0-9a-f]{12}`)
	hostnameRe = regexp.MustCompile(`^(?:[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z][a-z0-9-]*[a-z0-9]$`)
	addedCNAME = regexp.MustCompile(`Added CNAME (\S+) which will route`)
	alreadyRe  = regexp.MustCompile(`(?i)already exists`)
	notFoundRe = regexp.MustCompile(`(?i)not found`)
)

// Tunnel sets up a Cloudflare tunnel that belongs to GodCLI alone. The user's
// own tunnels, configuration and DNS records are never changed: every command
// names GodCLI's configuration, and a name that exists is refused.
type Tunnel struct {
	dir, home  string
	findBinary func() string
	run        func(name string, args, env []string, timeout time.Duration, until *regexp.Regexp) (result, error)
	proc       *process
	// OnRemoved runs when the address is deleted: the phones lose their access.
	OnRemoved func()

	mu          sync.Mutex // one change at a time: two could create two tunnels
	sm          sync.Mutex // guards the fields below
	installing  bool
	installFail bool
	signIn      string
	signInAt    time.Time
	port        int
	closing     bool
}

// NewTunnel keeps its files in dataDir/cloudflare.
func NewTunnel(dataDir string) *Tunnel {
	home, _ := os.UserHomeDir()
	return &Tunnel{
		dir: filepath.Join(dataDir, "cloudflare"), home: home,
		findBinary: FindCloudflared, run: runCommand, proc: newProcess(),
	}
}

// FindCloudflared is where cloudflared is installed, or "".
func FindCloudflared() string {
	name := "cloudflared"
	var dirs []string
	if runtime.GOOS == "windows" {
		name = "cloudflared.exe"
	}
	dirs = append(dirs, filepath.SplitList(os.Getenv("PATH"))...)
	if runtime.GOOS == "windows" {
		for _, root := range []string{os.Getenv("ProgramFiles(x86)"), os.Getenv("ProgramFiles")} {
			if root != "" {
				dirs = append(dirs, filepath.Join(root, "cloudflared"))
			}
		}
		if la := os.Getenv("LOCALAPPDATA"); la != "" {
			dirs = append(dirs, filepath.Join(la, "Microsoft", "WinGet", "Links"))
		}
	} else {
		dirs = append(dirs, "/opt/homebrew/bin", "/usr/local/bin", "/usr/bin")
	}
	for _, d := range dirs {
		if !filepath.IsAbs(d) {
			continue
		}
		p := filepath.Join(d, name)
		if fi, err := os.Stat(p); err == nil && !fi.IsDir() {
			return p
		}
	}
	return ""
}

func (t *Tunnel) path(name string) string { return filepath.Join(t.dir, name) }
func (t *Tunnel) signInHome() string      { return t.path("login-home") }
func (t *Tunnel) ownCert() string         { return filepath.Join(t.signInHome(), ".cloudflared", "cert.pem") }
func (t *Tunnel) userCert() string        { return filepath.Join(t.home, ".cloudflared", "cert.pem") }

func exists(p string) bool { _, err := os.Stat(p); return err == nil }

func (t *Tunnel) read() state {
	var s state
	if data, err := os.ReadFile(t.path("state.json")); err == nil {
		_ = json.Unmarshal(data, &s)
	}
	return s
}

func (t *Tunnel) write(s state) error {
	if err := os.MkdirAll(t.dir, 0o700); err != nil {
		return err
	}
	data, _ := json.MarshalIndent(s, "", "  ")
	return os.WriteFile(t.path("state.json"), data, 0o600)
}

func (t *Tunnel) findCert(s state) string {
	if exists(t.ownCert()) {
		return t.ownCert()
	}
	if !s.UsesOwnSignIn && exists(t.userCert()) {
		return t.userCert()
	}
	return ""
}

// env is this process's environment without TUNNEL_* settings, which would
// change what the commands do (such as forcing DNS records).
func env(extra ...string) []string {
	var out []string
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(strings.ToUpper(kv), "TUNNEL_") {
			out = append(out, kv)
		}
	}
	return append(out, extra...)
}

func (t *Tunnel) binary() (string, error) {
	b := t.findBinary()
	if b == "" {
		return "", &Error{409, "CLOUDFLARE_NOT_INSTALLED", "cloudflared is not installed on this computer."}
	}
	return b, nil
}

func fail(output string) error {
	output = strings.TrimSpace(output)
	if len(output) > 500 {
		output = output[len(output)-500:]
	}
	if output == "" {
		output = "cloudflared did not answer."
	}
	return &Error{502, "CLOUDFLARE_COMMAND_FAILED", output}
}

// writeConfig says where the tunnel leads: this server's port for it.
func (t *Tunnel) writeConfig(s state) error {
	if err := os.MkdirAll(t.dir, 0o700); err != nil {
		return err
	}
	t.sm.Lock()
	port := t.port
	t.sm.Unlock()
	lines := []string{"no-autoupdate: true"}
	if s.TunnelID != "" && s.Hostname != "" && port != 0 {
		q := strconv.Quote
		lines = []string{
			"tunnel: " + q(s.TunnelID),
			"credentials-file: " + q(t.path("credentials.json")),
			"ingress:",
			"  - hostname: " + q(s.Hostname),
			"    service: " + q(fmt.Sprintf("http://127.0.0.1:%d", port)),
			"  - service: \"http_status:404\"",
		}
	}
	return os.WriteFile(t.path("config.yml"), []byte(strings.Join(lines, "\n")+"\n"), 0o600)
}

func (t *Tunnel) tunnelCmd(cert string, args ...string) (result, error) {
	b, err := t.binary()
	if err != nil {
		return result{}, err
	}
	full := append([]string{"tunnel", "--config", t.path("config.yml"), "--origincert", cert}, args...)
	return t.run(b, full, env(), commandTimeout, nil)
}

func (t *Tunnel) startProcess(s state) error {
	t.sm.Lock()
	closing, port := t.closing, t.port
	t.sm.Unlock()
	if closing || port == 0 || s.TunnelID == "" {
		return nil
	}
	if err := t.writeConfig(s); err != nil {
		return err
	}
	b, err := t.binary()
	if err != nil {
		return err
	}
	t.proc.Start(b, []string{"tunnel", "--no-autoupdate", "--config", t.path("config.yml"), "run"}, env())
	return nil
}

// Hostname is the address phones use, "" while there is none.
func (t *Tunnel) Hostname() string { return t.read().Hostname }

// Status says what is there and what is missing.
func (t *Tunnel) Status() Status {
	t.sm.Lock()
	st := Status{CanInstall: runtime.GOOS == "windows", IsInstalling: t.installing, HasInstallFailed: t.installFail}
	signIn, signInAt := t.signIn, t.signInAt
	t.sm.Unlock()
	if t.findBinary() == "" {
		st.State = "not-installed"
		return st
	}
	s := t.read()
	if s.Hostname != "" {
		st.Hostname = s.Hostname
		connected := t.proc.State() == "connected"
		switch {
		case !s.Enabled:
			st.State = "off"
		case connected:
			st.State = "on"
		default:
			st.State = "connecting"
			st.LastError = t.proc.LastError()
		}
		return st
	}
	if t.findCert(s) != "" {
		t.sm.Lock()
		t.signIn = ""
		t.sm.Unlock()
		st.State = "no-address"
		return st
	}
	st.State = "signed-out"
	if signIn != "" && time.Since(signInAt) < signInTimeout {
		st.ActionURL = signIn
	}
	return st
}

// Install starts installing cloudflared with winget; Windows asks the user to allow it.
func (t *Tunnel) Install() (Status, error) {
	if runtime.GOOS != "windows" {
		return Status{}, &Error{400, "CLOUDFLARE_INSTALL_UNSUPPORTED", "cloudflared must be installed by hand on this system."}
	}
	t.sm.Lock()
	start := !t.installing && t.findBinary() == ""
	if start {
		t.installing, t.installFail = true, false
	}
	t.sm.Unlock()
	if start {
		go func() {
			_, _ = t.run("winget", []string{"install", "--id", "Cloudflare.cloudflared", "--exact", "--source", "winget", "--silent",
				"--accept-source-agreements", "--accept-package-agreements", "--disable-interactivity"}, nil, installTimeout, nil)
			t.sm.Lock()
			t.installing = false
			t.installFail = t.findBinary() == ""
			t.sm.Unlock()
		}()
	}
	return t.Status(), nil
}

// SignIn opens Cloudflare's page. The sign-in goes to a home of GodCLI's own,
// so the user's stays as it is.
func (t *Tunnel) SignIn(useOtherDomain bool) (Status, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	b, err := t.binary()
	if err != nil {
		return Status{}, err
	}
	s := t.read()
	if s.Hostname != "" {
		return Status{}, &Error{409, "CLOUDFLARE_ADDRESS_EXISTS", "Remove the current address first."}
	}
	if useOtherDomain {
		_ = os.Remove(t.ownCert())
		s.UsesOwnSignIn = true
		if err := t.write(s); err != nil {
			return Status{}, err
		}
	} else if t.findCert(s) != "" {
		return t.Status(), nil
	}
	if err := os.MkdirAll(t.signInHome(), 0o700); err != nil {
		return Status{}, err
	}
	r, err := t.run(b, []string{"tunnel", "login"}, env("HOME="+t.signInHome(), "USERPROFILE="+t.signInHome()), signInTimeout, signInPage)
	if err != nil {
		return Status{}, fail(err.Error())
	}
	if r.url == "" {
		return Status{}, fail(r.output)
	}
	t.sm.Lock()
	t.signIn, t.signInAt = r.url, time.Now()
	t.sm.Unlock()
	return t.Status(), nil
}

// CreateAddress creates the tunnel and the name that leads to it, then turns
// it on. Whatever does not work is undone.
func (t *Tunnel) CreateAddress(name string) (Status, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	host := strings.ToLower(strings.TrimSpace(name))
	if len(host) < 4 || len(host) > 253 || !hostnameRe.MatchString(host) {
		return Status{}, &Error{400, "CLOUDFLARE_INVALID_NAME", "Write a full name, such as godcli.example.com."}
	}
	s := t.read()
	if s.Hostname != "" {
		return Status{}, &Error{409, "CLOUDFLARE_ADDRESS_EXISTS", "Remove the current address first."}
	}
	cert := t.findCert(s)
	if cert == "" {
		return Status{}, &Error{409, "CLOUDFLARE_SIGNED_OUT", "Sign in to Cloudflare first."}
	}
	if err := t.writeConfig(state{}); err != nil {
		return Status{}, err
	}
	creds := t.path("credentials.json")
	_ = os.Remove(creds)
	suffix := make([]byte, 4)
	_, _ = rand.Read(suffix)
	created, err := t.tunnelCmd(cert, "create", "--credentials-file", creds, "--output", "json", "godcli-"+hex.EncodeToString(suffix))
	if err != nil {
		return Status{}, err
	}
	id := tunnelID.FindString(created.output)
	if created.exitCode != 0 || id == "" {
		return Status{}, fail(created.output)
	}
	routed, err := t.tunnelCmd(cert, "route", "dns", id, host)
	if err != nil {
		return Status{}, err
	}
	// For a name of another domain, cloudflared appends the one it is signed in to.
	actual := ""
	if m := addedCNAME.FindStringSubmatch(routed.output); m != nil {
		actual = strings.ToLower(m[1])
	}
	if routed.exitCode != 0 || (actual != "" && actual != host) {
		if undo, err := t.tunnelCmd(cert, "delete", "-f", id); err != nil || undo.exitCode != 0 {
			fmt.Fprintf(os.Stderr, "cloudflare: the unused tunnel %s could not be deleted: delete it on Cloudflare's site\n", id)
		}
		_ = os.Remove(creds)
		switch {
		case actual != "" && actual != host:
			return Status{}, &Error{409, "CLOUDFLARE_WRONG_DOMAIN", "That domain is not the one you signed in to: Cloudflare made " + actual + " instead. Delete that record on Cloudflare's site."}
		case alreadyRe.MatchString(routed.output):
			return Status{}, &Error{409, "CLOUDFLARE_NAME_TAKEN", "That name is already in use: choose another one."}
		}
		return Status{}, fail(routed.output)
	}
	s.Hostname, s.TunnelID, s.CertPath, s.Enabled = host, id, cert, true
	if err := t.write(s); err != nil {
		return Status{}, err
	}
	if err := t.startProcess(s); err != nil {
		return Status{}, err
	}
	return t.Status(), nil
}

// Enable turns the tunnel on.
func (t *Tunnel) Enable() (Status, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	s := t.read()
	if s.Hostname != "" {
		s.Enabled = true
		if err := t.write(s); err != nil {
			return Status{}, err
		}
		if err := t.startProcess(s); err != nil {
			return Status{}, err
		}
	}
	return t.Status(), nil
}

// Disable closes the tunnel; the address stays and works again once enabled.
func (t *Tunnel) Disable() (Status, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	s := t.read()
	if s.Hostname != "" {
		s.Enabled = false
		if err := t.write(s); err != nil {
			return Status{}, err
		}
	}
	t.proc.Stop()
	return t.Status(), nil
}

// Remove deletes GodCLI's tunnel. The DNS record stays: cloudflared cannot delete it.
func (t *Tunnel) Remove() (Status, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	s := t.read()
	t.proc.Stop()
	if s.TunnelID != "" && s.CertPath != "" {
		r, err := t.tunnelCmd(s.CertPath, "delete", "-f", s.TunnelID)
		if err != nil {
			return Status{}, err
		}
		if r.exitCode != 0 && !notFoundRe.MatchString(r.output) {
			s.Enabled = false
			_ = t.write(s)
			return Status{}, fail(r.output)
		}
	}
	_ = os.Remove(t.path("credentials.json"))
	if err := t.write(state{UsesOwnSignIn: s.UsesOwnSignIn}); err != nil {
		return Status{}, err
	}
	if t.OnRemoved != nil {
		t.OnRemoved()
	}
	return t.Status(), nil
}

// Start is called once the tunnel's port is open: the tunnel starts if it was on.
func (t *Tunnel) Start(port int) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.sm.Lock()
	t.port = port
	t.sm.Unlock()
	s := t.read()
	if !s.Enabled || t.findBinary() == "" {
		return nil
	}
	// Beside the start: only one GodCLI runs on this folder, so any other is a leftover.
	go endOrphans(t.path("config.yml"), os.Getpid())
	return t.startProcess(s)
}

// Stop ends the tunnel when GodCLI closes; it starts again with the next start.
func (t *Tunnel) Stop() {
	t.sm.Lock()
	t.closing = true
	t.sm.Unlock()
	t.proc.Stop()
}
