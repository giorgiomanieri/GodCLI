package remote

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

func TestMain(m *testing.M) {
	if os.Getenv("GODCLI_TEST_SLEEP") == "1" {
		time.Sleep(time.Minute)
		return
	}
	os.Exit(m.Run())
}

// fakeCloudflared runs a program named cloudflared.exe on a configuration.
func fakeCloudflared(t *testing.T, config string) (*exec.Cmd, chan struct{}) {
	t.Helper()
	self, err := os.ReadFile(os.Args[0])
	if err != nil {
		t.Fatal(err)
	}
	exe := filepath.Join(t.TempDir(), "cloudflared.exe")
	if err := os.WriteFile(exe, self, 0o700); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(exe, "tunnel", "--config", config, "run")
	cmd.Env = append(os.Environ(), "GODCLI_TEST_SLEEP=1")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() { _ = cmd.Wait(); close(done) }()
	t.Cleanup(func() { _ = cmd.Process.Kill(); <-done })
	return cmd, done
}

func ended(done chan struct{}, within time.Duration) bool {
	select {
	case <-done:
		return true
	case <-time.After(within):
		return false
	}
}

func TestCloudflaredEndsWithItsJob(t *testing.T) {
	h, err := newJob()
	if err != nil {
		t.Fatal(err)
	}
	cmd, done := fakeCloudflared(t, "x.yml")
	if err := assign(h, cmd); err != nil {
		t.Fatal(err)
	}
	// What Windows does when GodCLI ends, however it ends.
	windows.CloseHandle(h)
	if !ended(done, 5*time.Second) {
		t.Fatal("cloudflared outlived GodCLI")
	}
}

func TestOrphansOnOurConfigurationEnd(t *testing.T) {
	ours := filepath.Join(t.TempDir(), "config.yml")
	_, orphan := fakeCloudflared(t, ours)
	_, other := fakeCloudflared(t, filepath.Join(t.TempDir(), "config.yml"))
	endOrphans(ours, os.Getpid())
	if ended(orphan, 500*time.Millisecond) {
		t.Fatal("the one this program started was ended")
	}
	endOrphans(ours, 1)
	if !ended(orphan, 5*time.Second) {
		t.Fatal("the orphan still runs")
	}
	if ended(other, 100*time.Millisecond) {
		t.Fatal("a tunnel of the user's was ended")
	}
}
