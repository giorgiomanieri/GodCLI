package tailscale

import (
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"
)

// The test binary is also the fake tailscale: with GODCLI_FAKE_TAILSCALE set
// it reads and writes the fake state in that folder and logs its arguments.
func TestMain(m *testing.M) {
	if dir := os.Getenv("GODCLI_FAKE_TAILSCALE"); dir != "" {
		os.Exit(fake(dir, os.Args[1:]))
	}
	os.Exit(m.Run())
}

type fakeState struct {
	Backend string
	DNS     string
	Magic   bool
	AuthURL string
	Consent string
	Serve   map[string]map[string]string // "host:443" -> path -> proxy
}

func fake(dir string, args []string) int {
	f, _ := os.OpenFile(filepath.Join(dir, "args.log"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	fmt.Fprintln(f, strings.Join(args, " "))
	f.Close()
	var st fakeState
	b, err := os.ReadFile(filepath.Join(dir, "state.json"))
	if err != nil || json.Unmarshal(b, &st) != nil {
		fmt.Println("failed to connect to local tailscaled")
		return 1
	}
	save := func() { b, _ := json.Marshal(st); _ = os.WriteFile(filepath.Join(dir, "state.json"), b, 0o600) }
	join := strings.Join(args, " ")
	switch {
	case strings.Contains(join, "funnel"):
		return 3
	case join == "status --json --peers=false":
		fmt.Println("Warning: client version != tailscaled server version")
		out, _ := json.Marshal(map[string]any{"BackendState": st.Backend, "AuthURL": st.AuthURL,
			"Self":           map[string]any{"HostName": "PC", "DNSName": st.DNS, "TailscaleIPs": []string{"100.64.0.1", "fd7a:115c:a1e0::1", "bogus"}},
			"CurrentTailnet": map[string]any{"Name": "me@example.com", "MagicDNSEnabled": st.Magic}})
		fmt.Println(string(out))
	case join == "serve status --json":
		if len(st.Serve) == 0 {
			fmt.Println("No serve config")
			return 0
		}
		web := map[string]any{}
		tcp := map[string]any{}
		for hp, paths := range st.Serve {
			hs := map[string]any{}
			for p, proxy := range paths {
				hs[p] = map[string]string{"Proxy": proxy}
			}
			web[hp] = map[string]any{"Handlers": hs}
			_, port, _ := net.SplitHostPort(hp)
			tcp[port] = map[string]bool{"HTTPS": true}
		}
		out, _ := json.Marshal(map[string]any{"TCP": tcp, "Web": web})
		fmt.Println(string(out))
	case len(args) == 5 && args[0] == "serve" && args[1] == "--bg" && args[2] == "--yes" && args[3] == "--https=443":
		if st.Consent != "" {
			fmt.Println("Serve is not enabled on your tailnet.\nTo enable, visit:\n\n         " + st.Consent)
			time.Sleep(300 * time.Millisecond)
			return 1
		}
		if st.Serve == nil {
			st.Serve = map[string]map[string]string{}
		}
		hp := strings.TrimSuffix(st.DNS, ".") + ":443"
		if st.Serve[hp] == nil {
			st.Serve[hp] = map[string]string{}
		}
		st.Serve[hp]["/"] = args[4]
		save()
	case join == "serve --yes --https=443 off":
		delete(st.Serve, strings.TrimSuffix(st.DNS, ".")+":443")
		save()
	case join == "serve --yes --https=443 --set-path=/ off":
		delete(st.Serve[strings.TrimSuffix(st.DNS, ".")+":443"], "/")
		save()
	default:
		fmt.Println("unknown command: " + join)
		return 2
	}
	return 0
}

type rig struct {
	t    *testing.T
	dir  string
	data string
	svc  *Service
}

func newRig(t *testing.T, st *fakeState) *rig {
	dir := t.TempDir()
	t.Setenv("GODCLI_FAKE_TAILSCALE", dir)
	r := &rig{t: t, dir: dir, data: t.TempDir()}
	if st != nil {
		r.set(*st)
	}
	exe, _ := os.Executable()
	r.svc = New(r.data)
	r.svc.Find = func() string { return exe }
	return r
}

func (r *rig) set(st fakeState) {
	b, _ := json.Marshal(st)
	if err := os.WriteFile(filepath.Join(r.dir, "state.json"), b, 0o600); err != nil {
		r.t.Fatal(err)
	}
}

func (r *rig) state() fakeState {
	var st fakeState
	b, _ := os.ReadFile(filepath.Join(r.dir, "state.json"))
	_ = json.Unmarshal(b, &st)
	return st
}

func (r *rig) args() string {
	b, _ := os.ReadFile(filepath.Join(r.dir, "args.log"))
	return string(b)
}

func running() *fakeState {
	return &fakeState{Backend: "Running", DNS: "pc.tail1234.ts.net.", Magic: true}
}

func TestStates(t *testing.T) {
	r := newRig(t, nil)
	r.svc.Find = func() string { return "" }
	if st := r.svc.Status(); st.State != "not-installed" || st.DownloadURL != DownloadURL {
		t.Fatalf("not installed: %+v", st)
	}
	r = newRig(t, nil) // no state file: tailscaled does not answer
	if st := r.svc.Status(); st.State != "not-running" {
		t.Fatalf("not running: %+v", st)
	}
	cases := []struct {
		st     fakeState
		state  string
		action string
	}{
		{fakeState{Backend: "NeedsLogin", AuthURL: "https://login.tailscale.com/a/abc123"}, "signed-out", "https://login.tailscale.com/a/abc123"},
		{fakeState{Backend: "NeedsLogin", AuthURL: "https://evil.example.com/a/abc"}, "signed-out", ""},
		{fakeState{Backend: "NeedsLogin", AuthURL: "https://login.tailscale.com/a/x\" onclick=\"y"}, "signed-out", ""},
		{fakeState{Backend: "NeedsMachineAuth"}, "needs-approval", approvalPage},
		{fakeState{Backend: "Stopped"}, "stopped", ""},
		{fakeState{Backend: "Starting"}, "starting", ""},
		{fakeState{Backend: "Running", DNS: "pc.tail1234.ts.net.", Magic: false}, "no-https", ""},
		{fakeState{Backend: "Running", DNS: "", Magic: true}, "no-https", ""},
		{fakeState{Backend: "Running", DNS: "bad host!.ts.net.", Magic: true}, "no-https", ""},
		{*running(), "off", ""},
	}
	for _, c := range cases {
		r.set(c.st)
		st := r.svc.Status()
		if st.State != c.state || st.ActionURL != c.action {
			t.Fatalf("%+v: got %+v", c.st, st)
		}
	}
	st := r.svc.Status()
	if st.Hostname != "pc.tail1234.ts.net" || st.Machine != "PC" || st.Tailnet != "me@example.com" || len(st.IPs) != 2 {
		t.Fatalf("details: %+v", st)
	}
	if _, err := r.svc.Enable(); err == nil {
		t.Fatal("enabled without a gate")
	}
}

func get(t *testing.T, url string) (int, string) {
	resp, err := http.Get(url)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b)
}

func gate() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = io.WriteString(w, "gate") })
}

func TestEnableDisable(t *testing.T) {
	r := newRig(t, running())
	ctx, cancel := contextWithCancel()
	defer cancel()
	r.svc.Attach(ctx, gate())
	st, err := r.svc.Enable()
	if err != nil || st.State != "on" || st.URL != "https://pc.tail1234.ts.net" {
		t.Fatalf("enable: %+v %v", st, err)
	}
	port := r.svc.Port()
	if port == 0 {
		t.Fatal("no listener")
	}
	if code, body := get(t, "http://127.0.0.1:"+strconv.Itoa(port)+"/"); code != 200 || body != "gate" {
		t.Fatalf("listener: %d %q", code, body)
	}
	if got := r.state().Serve["pc.tail1234.ts.net:443"]["/"]; got != target(port) {
		t.Fatalf("rule %q", got)
	}
	if strings.Contains(r.args(), "funnel") {
		t.Fatal("funnel used")
	}
	if r.svc.Hostname() != "pc.tail1234.ts.net" {
		t.Fatal("hostname")
	}
	// Enabling again changes nothing.
	if st, err := r.svc.Enable(); err != nil || st.State != "on" || strings.Count(r.args(), "serve --bg") != 1 {
		t.Fatalf("enable twice: %+v %v\n%s", st, err, r.args())
	}
	st, err = r.svc.Disable()
	if err != nil || st.State != "off" {
		t.Fatalf("disable: %+v %v", st, err)
	}
	if len(r.state().Serve) != 0 || r.svc.Port() != 0 {
		t.Fatalf("left behind: %+v", r.state().Serve)
	}
	if _, err := os.Stat(filepath.Join(r.data, configName)); !os.IsNotExist(err) {
		t.Fatal("config kept")
	}
	if _, err := http.Get("http://127.0.0.1:" + strconv.Itoa(port) + "/"); err == nil {
		t.Fatal("listener still open")
	}
}

func TestUsersOwnShares(t *testing.T) {
	st := running()
	st.Serve = map[string]map[string]string{"pc.tail1234.ts.net:443": {"/": "http://127.0.0.1:3000"}}
	r := newRig(t, st)
	ctx, cancel := contextWithCancel()
	defer cancel()
	r.svc.Attach(ctx, gate())
	if s := r.svc.Status(); s.State != "off" || !s.PortBusy {
		t.Fatalf("busy: %+v", s)
	}
	if _, err := r.svc.Enable(); err != ErrPortBusy {
		t.Fatalf("enable over the user's share: %v", err)
	}
	if _, err := r.svc.Disable(); err != nil {
		t.Fatal(err)
	}
	if r.state().Serve["pc.tail1234.ts.net:443"]["/"] != "http://127.0.0.1:3000" || strings.Contains(r.args(), " off") {
		t.Fatalf("the user's share was touched:\n%s", r.args())
	}

	// GodCLI's rule beside another path of the user's: only "/" goes.
	r2 := newRig(t, running())
	r2.svc.Attach(ctx, gate())
	if _, err := r2.svc.Enable(); err != nil {
		t.Fatal(err)
	}
	s2 := r2.state()
	s2.Serve["pc.tail1234.ts.net:443"]["/files"] = "http://127.0.0.1:4000"
	r2.set(s2)
	if _, err := r2.svc.Disable(); err != nil {
		t.Fatal(err)
	}
	if got := r2.state().Serve["pc.tail1234.ts.net:443"]; got["/files"] != "http://127.0.0.1:4000" || got["/"] != "" {
		t.Fatalf("other path: %+v", got)
	}
}

func TestConsentPage(t *testing.T) {
	st := running()
	st.Consent = "https://login.tailscale.com/f/serve?node=abc123"
	r := newRig(t, st)
	ctx, cancel := contextWithCancel()
	defer cancel()
	r.svc.Attach(ctx, gate())
	s, err := r.svc.Enable()
	if err != nil || s.State != "off" || s.ActionURL != st.Consent {
		t.Fatalf("consent: %+v %v", s, err)
	}
	// Once allowed, the next Enable shares it.
	st.Consent = ""
	r.set(*st)
	if s, err := r.svc.Enable(); err != nil || s.State != "on" || s.ActionURL != "" {
		t.Fatalf("after consent: %+v %v", s, err)
	}
}

func TestRefusals(t *testing.T) {
	ctx, cancel := contextWithCancel()
	defer cancel()
	for _, c := range []struct {
		st  fakeState
		err error
	}{
		{fakeState{Backend: "NeedsLogin"}, ErrNotConnected},
		{fakeState{Backend: "Stopped"}, ErrNotConnected},
		{fakeState{Backend: "Running", DNS: "pc.ts.net.", Magic: false}, ErrNoHTTPS},
	} {
		r := newRig(t, &c.st)
		r.svc.Attach(ctx, gate())
		if _, err := r.svc.Enable(); err != c.err {
			t.Fatalf("%+v: %v", c.st, err)
		}
		if strings.Contains(r.args(), "serve --bg") {
			t.Fatal("served anyway")
		}
	}
	r := newRig(t, running())
	r.svc.Find = func() string { return "" }
	if _, err := r.svc.Enable(); err != ErrNotInstalled {
		t.Fatal(err)
	}
}

// A port taken by another program while GodCLI was closed: the rule moves.
func TestRestoreMovesRule(t *testing.T) {
	r := newRig(t, running())
	ctx, cancel := contextWithCancel()
	r.svc.Attach(ctx, gate())
	if _, err := r.svc.Enable(); err != nil {
		t.Fatal(err)
	}
	old := r.svc.Port()
	cancel() // GodCLI closes
	deadline := time.Now().Add(3 * time.Second)
	var squat net.Listener
	for time.Now().Before(deadline) {
		var err error
		if squat, err = net.Listen("tcp", "127.0.0.1:"+strconv.Itoa(old)); err == nil {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if squat == nil {
		t.Fatal("port not released")
	}
	defer squat.Close()

	svc := New(r.data)
	svc.Find = r.svc.Find
	ctx2, cancel2 := contextWithCancel()
	defer cancel2()
	svc.Attach(ctx2, gate())
	for end := time.Now().Add(8 * time.Second); time.Now().Before(end); {
		if svc.Port() != 0 && svc.Port() != old && r.state().Serve["pc.tail1234.ts.net:443"]["/"] == target(svc.Port()) {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("rule not moved: port %d old %d rule %q", svc.Port(), old, r.state().Serve["pc.tail1234.ts.net:443"]["/"])
}

func TestRunCommand(t *testing.T) {
	r := newRig(t, &fakeState{Backend: "Running", DNS: "pc.ts.net.", Consent: "https://login.tailscale.com/f/x1"})
	exe := r.svc.Find()
	res, err := RunCommand(exe, []string{"serve", "--bg", "--yes", "--https=443", "http://127.0.0.1:1"}, 10*time.Second, tailscalePage)
	if err != nil || res.URL != "https://login.tailscale.com/f/x1" {
		t.Fatalf("until: %+v %v", res, err)
	}
	res, err = RunCommand(exe, []string{"what"}, 10*time.Second, nil)
	if err != nil || res.ExitCode != 2 || !strings.Contains(res.Output, "unknown command") {
		t.Fatalf("exit: %+v %v", res, err)
	}
	// An argument with spaces and quotes stays one argument.
	res, _ = RunCommand(exe, []string{"x \"y\" & z"}, 10*time.Second, nil)
	if !strings.Contains(r.args(), "x \"y\" & z") {
		t.Fatalf("args: %s", r.args())
	}
	if _, err := RunCommand(filepath.Join(t.TempDir(), "missing.exe"), nil, time.Second, nil); err == nil {
		t.Fatal("missing binary ran")
	}
	if !regexp.MustCompile(`^https://login\.tailscale\.com/`).MatchString(safePage("https://login.tailscale.com/a/1")) || safePage("https://login.tailscale.com.evil.com/a") != "" {
		t.Fatal("safePage")
	}
}
