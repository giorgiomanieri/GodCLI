package remote

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

type fakeRun struct {
	calls   [][]string
	answers map[string]result
}

func (f *fakeRun) run(name string, args, env []string, timeout time.Duration, until *regexp.Regexp) (result, error) {
	f.calls = append(f.calls, args)
	for k, v := range f.answers {
		if strings.Contains(strings.Join(args, " "), k) {
			return v, nil
		}
	}
	return result{exitCode: 0}, nil
}

func newTest(t *testing.T, f *fakeRun) *Tunnel {
	dir := t.TempDir()
	tn := NewTunnel(dir)
	tn.home = filepath.Join(dir, "home")
	tn.findBinary = func() string { return "cloudflared" }
	tn.run = f.run
	return tn
}

func cert(t *testing.T, tn *Tunnel) {
	p := tn.userCert()
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte("cert"), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestStatusSteps(t *testing.T) {
	f := &fakeRun{}
	tn := newTest(t, f)
	tn.findBinary = func() string { return "" }
	if s := tn.Status(); s.State != "not-installed" {
		t.Fatal(s.State)
	}
	tn.findBinary = func() string { return "cloudflared" }
	if s := tn.Status(); s.State != "signed-out" {
		t.Fatal(s.State)
	}
	cert(t, tn)
	if s := tn.Status(); s.State != "no-address" {
		t.Fatal(s.State)
	}
}

func TestCreateAddress(t *testing.T) {
	id := "2cf6c2a2-bc09-40bf-8656-d708dabb0ecf"
	f := &fakeRun{answers: map[string]result{
		" create ":  {output: `{"id":"` + id + `"}`},
		"route dns": {output: "Added CNAME godcli.example.com which will route to this tunnel"},
	}}
	tn := newTest(t, f)
	cert(t, tn)
	if _, err := tn.CreateAddress("Not a name"); err == nil {
		t.Fatal("invalid name accepted")
	}
	tn.proc.start = nil // the tunnel does not start without a port
	s, err := tn.CreateAddress("GodCLI.example.com")
	if err != nil {
		t.Fatal(err)
	}
	if s.Hostname != "godcli.example.com" || tn.read().TunnelID != id || !tn.read().Enabled {
		t.Fatalf("%+v %+v", s, tn.read())
	}
	// Every command names GodCLI's own configuration.
	for _, c := range f.calls {
		if !strings.Contains(strings.Join(c, " "), filepath.Join(tn.dir, "config.yml")) {
			t.Fatalf("a command without GodCLI's config: %v", c)
		}
	}
	if _, err := tn.CreateAddress("other.example.com"); err == nil {
		t.Fatal("a second address")
	}
}

func TestCreateAddressWrongDomainIsUndone(t *testing.T) {
	id := "2cf6c2a2-bc09-40bf-8656-d708dabb0ecf"
	f := &fakeRun{answers: map[string]result{
		" create ":  {output: id},
		"route dns": {output: "Added CNAME godcli.other.com.example.com which will route"},
	}}
	tn := newTest(t, f)
	cert(t, tn)
	_, err := tn.CreateAddress("godcli.other.com")
	if e, ok := AsError(err); !ok || e.Code != "CLOUDFLARE_WRONG_DOMAIN" {
		t.Fatalf("%v", err)
	}
	last := strings.Join(f.calls[len(f.calls)-1], " ")
	if !strings.Contains(last, "delete -f "+id) || tn.read().Hostname != "" {
		t.Fatalf("not undone: %s", last)
	}
}

func TestProcessReadsConnections(t *testing.T) {
	p := newProcess()
	p.wanted = true
	p.readLine("2026-12-19T10:00:00Z ERR failed to dial edge error=x")
	if p.State() != "connecting" || !strings.Contains(p.LastError(), "failed to dial") {
		t.Fatal(p.State(), p.LastError())
	}
	p.readLine("INF Registered tunnel connection connIndex=0 event=0 ip=1.2.3.4 location=mxp")
	if p.State() != "connected" || p.LastError() != "" {
		t.Fatal(p.State())
	}
	p.readLine("WRN Connection terminated connIndex=0")
	if p.State() != "connecting" {
		t.Fatal(p.State())
	}
}
