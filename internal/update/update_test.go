package update

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

func TestNewer(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want bool
	}{{"v0.2.0", "0.1.9", true}, {"0.1.10", "0.1.9", true}, {"1.0.0", "1.0.0", false}, {"0.9.0", "1.0.0", false}, {"v1.0", "0.1.0", false}, {"1.0.0", "dev", false}} {
		if got := Newer(c.a, c.b); got != c.want {
			t.Errorf("Newer(%s, %s) = %v", c.a, c.b, got)
		}
	}
}

func sign(priv ed25519.PrivateKey, data []byte) []byte {
	sum := sha256.Sum256(data)
	return []byte(base64.StdEncoding.EncodeToString(ed25519.Sign(priv, sum[:])))
}

func TestVerify(t *testing.T) {
	pub, priv, _ := ed25519.GenerateKey(nil)
	file := []byte("new godcli")
	if err := Verify(pub, file, sign(priv, file)); err != nil {
		t.Fatal(err)
	}
	if Verify(pub, []byte("tampered"), sign(priv, file)) == nil {
		t.Fatal("a changed file passed")
	}
	_, other, _ := ed25519.GenerateKey(nil)
	if Verify(pub, file, sign(other, file)) == nil {
		t.Fatal("another key passed")
	}
}

func TestDisabledWithoutVersion(t *testing.T) {
	s := New("dev", t.TempDir())
	if s.Status().Enabled || s.Check(context.Background()).State != "idle" {
		t.Fatal("a development build checks for updates")
	}
}

func TestCheckRefusesOtherHostsAndInstalls(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"tag_name":"v9.0.0","body":"notes","assets":[{"name":"` + AssetName() + `","browser_download_url":"https://evil.example/x"},{"name":"` + AssetName() + `.sig","browser_download_url":"https://evil.example/x.sig"}]}`))
	}))
	defer srv.Close()
	s := New("1.0.0", t.TempDir())
	s.latest = srv.URL
	st := s.Check(context.Background())
	if st.State != "error" || st.Latest != "9.0.0" {
		t.Fatalf("%+v", st)
	}

	// Install swaps the files and keeps the old one aside.
	dir := t.TempDir()
	s.exe = filepath.Join(dir, "godcli.exe")
	os.WriteFile(s.exe, []byte("old"), 0o755)
	next := filepath.Join(dir, "next.exe")
	os.WriteFile(next, []byte("new"), 0o755)
	s.ready = next
	if ok, err := s.Install(); !ok || err != nil {
		t.Fatal(ok, err)
	}
	if b, _ := os.ReadFile(s.exe); string(b) != "new" {
		t.Fatal("not swapped")
	}
	if b, _ := os.ReadFile(s.exe + ".old"); string(b) != "old" {
		t.Fatal("old not kept")
	}
	s.Cleanup(false)
	if _, err := os.Stat(s.exe + ".old"); err == nil {
		t.Fatal("old not removed")
	}
}

// A new version that closes without saying it is up is replaced by the previous one.
func TestWatchGoesBack(t *testing.T) {
	dir := t.TempDir()
	s := New("1.0.0", dir)
	s.exe = filepath.Join(dir, "godcli.exe")
	os.WriteFile(s.exe, []byte("new"), 0o755)
	os.WriteFile(s.exe+".old", []byte("old"), 0o755)
	s.status.Latest = "1.1.0"
	cmd := exec.Command("go", "version")
	if err := cmd.Start(); err != nil {
		t.Skip(err)
	}
	// The previous one cannot start here (its bytes are not a program): what counts is the swap.
	_ = s.Watch(cmd, 5*time.Second, nil)
	if b, _ := os.ReadFile(s.exe); string(b) != "old" {
		t.Fatalf("not restored: %q", b)
	}
	if b, _ := os.ReadFile(s.failedFile()); string(b) != "1.1.0" {
		t.Fatalf("failed version not kept: %q", b)
	}
}

// A new version that says it is up stays.
func TestWatchKeepsStarted(t *testing.T) {
	dir := t.TempDir()
	s := New("1.1.0", dir)
	s.exe = filepath.Join(dir, "godcli.exe")
	os.WriteFile(s.exe, []byte("new"), 0o755)
	os.WriteFile(s.exe+".old", []byte("old"), 0o755)
	s.MarkStarted()
	cmd := exec.Command("go", "version")
	if err := cmd.Start(); err != nil {
		t.Skip(err)
	}
	if err := s.Watch(cmd, 5*time.Second, nil); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(s.exe); string(b) != "new" {
		t.Fatal("went back although it started")
	}
}

// A process still running the previous executable keeps ".old" from being
// removed (a hook left waiting): the update goes in all the same.
func TestInstallOverAStuckOld(t *testing.T) {
	dir := t.TempDir()
	s := New("1.0.0", dir)
	s.exe = filepath.Join(dir, "godcli.exe")
	os.WriteFile(s.exe, []byte("old"), 0o755)
	// A folder with something in it cannot be removed nor written over, like a running image.
	os.MkdirAll(filepath.Join(s.exe+".old", "held"), 0o755)
	s.ready = filepath.Join(dir, "next.exe")
	os.WriteFile(s.ready, []byte("new"), 0o755)
	if ok, err := s.Install(); !ok || err != nil {
		t.Fatal(ok, err)
	}
	if b, _ := os.ReadFile(s.exe + ".old"); string(b) != "old" {
		t.Fatal("old not kept")
	}
}
