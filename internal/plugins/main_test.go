package plugins

import (
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// TestMain lets the test binary stand in for a plugin's programs:
// "<test binary> fake-plugin <mode>".
func TestMain(m *testing.M) {
	if len(os.Args) > 2 && os.Args[1] == "fake-plugin" {
		fakePlugin(os.Args[2])
		return
	}
	os.Exit(m.Run())
}

func fakePlugin(mode string) {
	home := os.Getenv("HOME")
	if f, err := os.OpenFile(filepath.Join(home, "runs.txt"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600); err == nil {
		f.WriteString(mode + "\n")
		f.Close()
	}
	switch mode {
	case "crash":
		fmt.Fprintln(os.Stderr, "fake crash")
		os.Exit(3)
	case "silent":
		time.Sleep(time.Hour)
	case "build-ok":
		fmt.Println("built fine")
		_ = os.WriteFile(filepath.Join("ui", "built.txt"), []byte("ok"), 0o600)
		os.Exit(0)
	case "build-fail":
		fmt.Println("boom")
		os.Exit(2)
	case "serve":
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			os.Exit(4)
		}
		fmt.Println("starting up")
		fmt.Printf("{\"ready\":true,\"port\":%d}\n", ln.Addr().(*net.TCPAddr).Port)
		mux := http.NewServeMux()
		mux.HandleFunc("/env", func(w http.ResponseWriter, r *http.Request) { _ = json.NewEncoder(w).Encode(os.Environ()) })
		mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
			b, _ := io.ReadAll(r.Body)
			_ = json.NewEncoder(w).Encode(map[string]any{"method": r.Method, "path": r.URL.Path, "body": string(b)})
		})
		_ = http.Serve(ln, mux)
	}
	os.Exit(0)
}
