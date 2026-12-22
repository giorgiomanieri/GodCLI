package browser

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/giorgiomanieri/godcli/internal/chromeext"
)

// personEnv is a Chrome of the person's with two profiles, the extension in the second when has.
func personEnv(t *testing.T, has bool) (m *Manager, data string, starts *[][]string, onStart *func()) {
	t.Helper()
	data = t.TempDir()
	put := func(profile, body string) {
		if err := os.MkdirAll(filepath.Join(data, profile), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(data, profile, "Secure Preferences"), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	put("Default", `{"extensions":{"settings":{"other":{"path":"x"}}}}`)
	if has {
		put("Profile 1", `{"extensions":{"settings":{"`+chromeext.ID+`":{"path":"C:\\x"}}}}`)
	}
	oldC, oldS, oldO, oldW := personChromes, startPerson, waitOpen, waitStarted
	t.Cleanup(func() { personChromes, startPerson, waitOpen, waitStarted = oldC, oldS, oldO, oldW })
	waitOpen, waitStarted = 300*time.Millisecond, 300*time.Millisecond
	personChromes = func() []personChrome { return []personChrome{{"chrome", data}} }
	starts, onStart = &[][]string{}, new(func())
	startPerson = func(_ string, args ...string) error {
		*starts = append(*starts, args)
		if *onStart != nil {
			(*onStart)()
		}
		return nil
	}
	return NewManager(t.TempDir(), nil), data, starts, onStart
}

func connectBridge(b *Bridge) {
	b.mu.Lock()
	b.ws = &websocket.Conn{}
	b.mu.Unlock()
}

func TestReachChromeOpensTheProfileWithTheExtension(t *testing.T) {
	m, _, starts, onStart := personEnv(t, true)
	*onStart = func() { connectBridge(m.Bridge) }
	var wg sync.WaitGroup
	for range 3 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := m.reachChrome(context.Background()); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if len(*starts) != 1 || (*starts)[0][0] != "--profile-directory=Profile 1" {
		t.Fatalf("starts: %v", *starts)
	}
}

func TestReachChromeWithoutTheExtensionOpensNothing(t *testing.T) {
	m, _, starts, _ := personEnv(t, false)
	if err := m.reachChrome(context.Background()); !errors.Is(err, ErrNoChrome) || len(*starts) != 0 {
		t.Fatalf("%v, starts: %v", err, *starts)
	}
}

func TestReachChromeWaitsForAnOpenOneFirst(t *testing.T) {
	m, data, starts, _ := personEnv(t, true)
	lock := "SingletonLock"
	if runtime.GOOS == "windows" {
		lock = "lockfile"
	}
	if err := os.WriteFile(filepath.Join(data, lock), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	time.AfterFunc(50*time.Millisecond, func() { connectBridge(m.Bridge) })
	if err := m.reachChrome(context.Background()); err != nil || len(*starts) != 0 {
		t.Fatalf("%v, starts: %v", err, *starts)
	}
}

func TestReachChromeSaysWhenItNeverConnects(t *testing.T) {
	m, _, starts, _ := personEnv(t, true)
	if err := m.reachChrome(context.Background()); !errors.Is(err, ErrNoChrome) || len(*starts) != 1 {
		t.Fatalf("%v, starts: %v", err, *starts)
	}
}
