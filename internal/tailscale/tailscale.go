// Package tailscale makes GodCLI reachable from the user's own devices through
// Tailscale: "tailscale serve" shares, on the tailnet only (never Funnel), an
// HTTPS address that leads to a loopback listener of GodCLI behind the phone gate.
package tailscale

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
)

// DownloadURL is Tailscale's official download page.
const DownloadURL = "https://tailscale.com/download"

// HTTPSPort is the only port GodCLI shares: the phone app reads an address without a port.
const HTTPSPort = 443

const (
	statusTimeout  = 10 * time.Second
	commandTimeout = 30 * time.Second
	// How long "serve" may wait for the user to allow HTTPS addresses on Tailscale's page.
	consentTimeout = 10 * time.Minute
	approvalPage   = "https://login.tailscale.com/admin/machines"
	configName     = "tailscale.json"
)

// A Tailscale page the user must open: the sign-in, or the consent to HTTPS addresses.
var tailscalePage = regexp.MustCompile(`https://login\.tailscale\.com/[A-Za-z0-9/_\-.?=&%]+`)

var hostName = regexp.MustCompile(`^(?:[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z][a-z0-9-]*[a-z0-9]$`)

// Status is where this computer stands (docs/TAILSCALE.md).
type Status struct {
	// State: not-installed, not-running, signed-out, needs-approval, stopped,
	// starting, no-https, off, on.
	State string `json:"state"`
	// Machine is the computer's name on the tailnet, Hostname its MagicDNS name.
	Machine  string   `json:"machine,omitempty"`
	Hostname string   `json:"hostname,omitempty"`
	Tailnet  string   `json:"tailnet,omitempty"`
	IPs      []string `json:"ips,omitempty"`
	// URL is the address to open on the phone, only while on.
	URL string `json:"url,omitempty"`
	// ActionURL is a Tailscale page the user must open to go on.
	ActionURL string `json:"actionUrl,omitempty"`
	// PortBusy: the user already shares something else on port 443, which GodCLI never replaces.
	PortBusy    bool   `json:"portBusy"`
	DownloadURL string `json:"downloadUrl"`
	LastError   string `json:"lastError,omitempty"`
}

// Error is a refusal with a code for the interface.
type Error struct {
	Status  int
	Code    string
	Message string
}

func (e *Error) Error() string { return e.Message }

// AsError finds an *Error in err.
func AsError(err error) (*Error, bool) {
	var e *Error
	ok := errors.As(err, &e)
	return e, ok
}

var (
	ErrNotInstalled = &Error{http.StatusConflict, "TAILSCALE_NOT_INSTALLED", "Tailscale is not installed on this computer."}
	ErrNotConnected = &Error{http.StatusConflict, "TAILSCALE_NOT_CONNECTED", "This computer is not connected to Tailscale."}
	ErrNoHTTPS      = &Error{http.StatusConflict, "TAILSCALE_NO_HTTPS", "MagicDNS is off: Tailscale gives this computer no HTTPS address."}
	ErrPortBusy     = &Error{http.StatusConflict, "TAILSCALE_PORT_BUSY", "Tailscale already shares something else on port 443."}
	ErrNotOn        = &Error{http.StatusConflict, "TAILSCALE_NOT_ON", "GodCLI is not shared on Tailscale."}
)

func commandFailed(r Result) error {
	msg := strings.TrimSpace(r.Output)
	if len(msg) > 300 {
		msg = msg[len(msg)-300:]
	}
	if msg == "" {
		msg = "Tailscale did not answer."
	}
	return &Error{http.StatusBadGateway, "TAILSCALE_COMMAND_FAILED", msg}
}

// Service drives the tailscale command and keeps the loopback listener Tailscale leads to.
type Service struct {
	dataDir string
	// Find is where tailscale is ("" when not installed); Run runs it. Tests replace both.
	Find func() string
	Run  Runner

	op sync.Mutex // one change at a time

	mu       sync.Mutex
	consent  string
	lastErr  string
	gate     http.Handler
	ln       net.Listener
	srv      *http.Server
	port     int
	starting bool
}

// New returns the service; its settings live in dataDir.
func New(dataDir string) *Service {
	return &Service{dataDir: dataDir, Find: FindBinary, Run: RunCommand}
}

// FindBinary is where tailscale is installed, or "".
func FindBinary() string {
	var candidates []string
	switch runtime.GOOS {
	case "windows":
		for _, env := range []string{"ProgramFiles", "ProgramW6432"} {
			if root := os.Getenv(env); root != "" {
				candidates = append(candidates, filepath.Join(root, "Tailscale", "tailscale.exe"))
			}
		}
	case "darwin":
		candidates = []string{"/Applications/Tailscale.app/Contents/MacOS/Tailscale", "/opt/homebrew/bin/tailscale", "/usr/local/bin/tailscale"}
	default:
		candidates = []string{"/usr/bin/tailscale", "/usr/local/bin/tailscale"}
	}
	for _, c := range candidates {
		if st, err := os.Stat(c); err == nil && !st.IsDir() {
			return c
		}
	}
	if p, err := exec.LookPath("tailscale"); err == nil && filepath.IsAbs(p) {
		return p
	}
	return ""
}

// target is what Tailscale's address leads to: GodCLI's gate listener.
func target(port int) string { return "http://127.0.0.1:" + strconv.Itoa(port) }

type selfStatus struct {
	BackendState string
	AuthURL      string
	Self         *struct {
		HostName     string
		DNSName      string
		TailscaleIPs []string
	}
	CurrentTailnet *struct {
		Name            string
		MagicDNSEnabled bool
	}
}

type serveConfig struct {
	TCP map[string]json.RawMessage
	Web map[string]struct {
		Handlers map[string]struct{ Proxy string }
	}
}

// decode reads the JSON in a command's output, after any warning printed before it.
func decode(out string, v any) bool {
	i := strings.IndexByte(out, '{')
	return i >= 0 && json.Unmarshal([]byte(out[i:]), v) == nil
}

func safePage(u string) string {
	if m := tailscalePage.FindString(u); m != "" && m == u {
		return u
	}
	return ""
}

// share is what port 443 leads to: own (GodCLI's rule), busy (the user's own share).
type share struct {
	own, busy bool
	others    int // handlers on 443 other than "/"
}

func (s *Service) readShare(bin, host string, port int) (share, error) {
	r, err := s.Run(bin, []string{"serve", "status", "--json"}, statusTimeout, nil)
	if err != nil {
		return share{}, err
	}
	var cfg serveConfig
	if r.ExitCode != 0 {
		return share{}, commandFailed(r)
	}
	if strings.TrimSpace(r.Output) != "" && !decode(r.Output, &cfg) {
		// "No serve config" and the like: nothing is shared.
		return share{}, nil
	}
	p := strconv.Itoa(HTTPSPort)
	var sh share
	for key, site := range cfg.Web {
		h, sp, err := net.SplitHostPort(key)
		if err != nil || sp != p {
			continue
		}
		root, ok := site.Handlers["/"]
		if ok && port != 0 && strings.EqualFold(h, host) && strings.TrimSuffix(root.Proxy, "/") == target(port) {
			sh.own = true
			sh.others = len(site.Handlers) - 1
		} else {
			sh.busy = true
		}
	}
	if _, ok := cfg.TCP[p]; ok && !sh.own {
		sh.busy = true
	}
	return sh, nil
}

// Status says what is there and what is missing.
func (s *Service) Status() Status {
	st := Status{DownloadURL: DownloadURL}
	bin := s.Find()
	if bin == "" {
		st.State = "not-installed"
		return st
	}
	r, err := s.Run(bin, []string{"status", "--json", "--peers=false"}, statusTimeout, nil)
	var self selfStatus
	if err != nil || !decode(r.Output, &self) {
		// tailscaled does not answer: the Tailscale service is not running.
		st.State = "not-running"
		return st
	}
	if self.Self != nil {
		st.Machine = self.Self.HostName
		if h := strings.ToLower(strings.TrimSuffix(self.Self.DNSName, ".")); hostName.MatchString(h) {
			st.Hostname = h
		}
		for _, ip := range self.Self.TailscaleIPs {
			if net.ParseIP(ip) != nil {
				st.IPs = append(st.IPs, ip)
			}
		}
	}
	if self.CurrentTailnet != nil {
		st.Tailnet = self.CurrentTailnet.Name
	}
	switch self.BackendState {
	case "Running":
	case "Stopped":
		st.State = "stopped"
		return st
	case "Starting":
		st.State = "starting"
		return st
	case "NeedsMachineAuth":
		st.State, st.ActionURL = "needs-approval", approvalPage
		return st
	default:
		st.State, st.ActionURL = "signed-out", safePage(self.AuthURL)
		return st
	}
	if st.Hostname == "" || (self.CurrentTailnet != nil && !self.CurrentTailnet.MagicDNSEnabled) {
		st.State = "no-https"
		return st
	}
	sh, err := s.readShare(bin, st.Hostname, s.savedPort())
	s.mu.Lock()
	defer s.mu.Unlock()
	st.LastError = s.lastErr
	if err != nil {
		st.State = "off"
		st.LastError = err.Error()
		return st
	}
	if sh.own {
		s.consent = ""
		st.State, st.URL = "on", "https://"+st.Hostname
		return st
	}
	st.State, st.PortBusy, st.ActionURL = "off", sh.busy, s.consent
	return st
}

// Hostname is the MagicDNS name phones pair with, "" unless GodCLI is shared.
func (s *Service) Hostname() string {
	if st := s.Status(); st.State == "on" {
		return st.Hostname
	}
	return ""
}

// Enable shares GodCLI on https://<machine>.<tailnet>.ts.net, for the tailnet only.
func (s *Service) Enable() (Status, error) {
	s.op.Lock()
	defer s.op.Unlock()
	bin := s.Find()
	if bin == "" {
		return s.Status(), ErrNotInstalled
	}
	st := s.Status()
	switch st.State {
	case "on":
		return st, nil
	case "no-https":
		return st, ErrNoHTTPS
	case "off":
	default:
		return st, ErrNotConnected
	}
	if st.PortBusy {
		return st, ErrPortBusy
	}
	port, err := s.listen()
	if err != nil {
		return st, err
	}
	// Never "funnel": the address exists only on the user's own tailnet.
	r, err := s.Run(bin, []string{"serve", "--bg", "--yes", "--https=" + strconv.Itoa(HTTPSPort), target(port)}, consentTimeout, tailscalePage)
	if err != nil {
		return s.Status(), commandFailed(Result{Output: err.Error()})
	}
	s.mu.Lock()
	s.consent = safePage(r.URL)
	s.lastErr = ""
	s.mu.Unlock()
	if r.URL == "" && r.ExitCode != 0 {
		return s.Status(), commandFailed(r)
	}
	return s.Status(), nil
}

// Disable removes GodCLI's rule, and nothing else the user shares.
func (s *Service) Disable() (Status, error) {
	s.op.Lock()
	defer s.op.Unlock()
	bin := s.Find()
	if bin == "" {
		return s.Status(), ErrNotInstalled
	}
	st := s.Status()
	if st.State == "on" {
		if err := s.removeRule(bin, st.Hostname, s.savedPort()); err != nil {
			return s.Status(), err
		}
	}
	s.mu.Lock()
	s.consent = ""
	s.mu.Unlock()
	s.closeListener()
	_ = os.Remove(s.configPath())
	return s.Status(), nil
}

func (s *Service) removeRule(bin, host string, port int) error {
	sh, err := s.readShare(bin, host, port)
	if err != nil || !sh.own {
		return err
	}
	args := []string{"serve", "--yes", "--https=" + strconv.Itoa(HTTPSPort)}
	if sh.others > 0 {
		// Other paths the user put on the same address stay.
		args = append(args, "--set-path=/")
	}
	r, err := s.Run(bin, append(args, "off"), commandTimeout, nil)
	if err != nil {
		return commandFailed(Result{Output: err.Error()})
	}
	if r.ExitCode != 0 {
		return commandFailed(r)
	}
	return nil
}

// --- the loopback listener Tailscale leads to ---

type config struct {
	Port int `json:"port"`
}

func (s *Service) configPath() string { return filepath.Join(s.dataDir, configName) }

func (s *Service) savedPort() int {
	s.mu.Lock()
	if s.port != 0 {
		defer s.mu.Unlock()
		return s.port
	}
	s.mu.Unlock()
	var c config
	b, err := os.ReadFile(s.configPath())
	if err != nil || json.Unmarshal(b, &c) != nil || c.Port < 1024 || c.Port > 65535 {
		return 0
	}
	return c.Port
}

func (s *Service) savePort(port int) error {
	b, _ := json.Marshal(config{Port: port})
	tmp := s.configPath() + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, s.configPath())
}

// Attach gives the service the gate its listener serves, and reopens the
// listener of an address shared before. It ends with ctx.
func (s *Service) Attach(ctx context.Context, gate http.Handler) {
	s.mu.Lock()
	s.gate = gate
	s.mu.Unlock()
	go func() {
		<-ctx.Done()
		s.closeListener()
	}()
	old := s.savedPort()
	if old == 0 || s.dataDir == "" {
		return
	}
	go s.restore(old)
}

// restore reopens the listener on the saved port. When another program has
// taken it, the rule moves to a new port: Tailscale must not lead there.
func (s *Service) restore(old int) {
	s.op.Lock()
	defer s.op.Unlock()
	port, err := s.listen()
	if err != nil || port == old {
		return
	}
	bin := s.Find()
	if bin == "" {
		return
	}
	st := s.statusFor(old)
	if !st {
		return
	}
	r, err := s.Run(bin, []string{"serve", "--bg", "--yes", "--https=" + strconv.Itoa(HTTPSPort), target(port)}, commandTimeout, nil)
	s.mu.Lock()
	defer s.mu.Unlock()
	if err != nil || r.ExitCode != 0 {
		s.lastErr = "The address could not be moved to GodCLI's new port."
	}
}

// statusFor reports whether GodCLI's rule still leads to port.
func (s *Service) statusFor(port int) bool {
	bin := s.Find()
	r, err := s.Run(bin, []string{"status", "--json", "--peers=false"}, statusTimeout, nil)
	var self selfStatus
	if err != nil || !decode(r.Output, &self) || self.Self == nil {
		return false
	}
	sh, err := s.readShare(bin, strings.ToLower(strings.TrimSuffix(self.Self.DNSName, ".")), port)
	return err == nil && sh.own
}

// listen opens the loopback listener (on the saved port when it is free) and saves its port.
func (s *Service) listen() (int, error) {
	s.mu.Lock()
	if s.ln != nil {
		defer s.mu.Unlock()
		return s.port, nil
	}
	gate := s.gate
	s.mu.Unlock()
	if gate == nil {
		return 0, &Error{http.StatusServiceUnavailable, "TAILSCALE_UNAVAILABLE", "Remote access is not ready."}
	}
	var ln net.Listener
	var err error
	if p := s.savedPort(); p != 0 {
		ln, err = net.Listen("tcp", "127.0.0.1:"+strconv.Itoa(p))
	}
	if ln == nil {
		if ln, err = net.Listen("tcp", "127.0.0.1:0"); err != nil {
			return 0, err
		}
	}
	port := ln.Addr().(*net.TCPAddr).Port
	if err := s.savePort(port); err != nil {
		_ = ln.Close()
		return 0, err
	}
	srv := &http.Server{Handler: gate, ReadHeaderTimeout: 10 * time.Second}
	s.mu.Lock()
	s.ln, s.srv, s.port = ln, srv, port
	s.mu.Unlock()
	go func() { _ = srv.Serve(ln) }()
	return port, nil
}

func (s *Service) closeListener() {
	s.mu.Lock()
	srv := s.srv
	s.ln, s.srv, s.port = nil, nil, 0
	s.mu.Unlock()
	if srv != nil {
		_ = srv.Close()
	}
}

// Port is the loopback port Tailscale leads to, 0 while there is none.
func (s *Service) Port() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.port
}
