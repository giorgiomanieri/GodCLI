package rtk

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestWithPath(t *testing.T) {
	exe := `C:\x\rtk.exe`
	for in, want := range map[string]string{
		"rtk go test ./...":                `"C:/x/rtk.exe" go test ./...`,
		"cd a && rtk go test | head -5":    `cd a && "C:/x/rtk.exe" go test | head -5`,
		"echo rtk ok":                      "echo rtk ok",
		"(rtk git status); rtk ls":         `("C:/x/rtk.exe" git status); "C:/x/rtk.exe" ls`,
	} {
		if got := WithPath(in, exe); got != want {
			t.Errorf("%q: got %q want %q", in, got, want)
		}
	}
}

func TestWithPathPS(t *testing.T) {
	if got := WithPathPS("rtk go test", `C:\x\rtk.exe`); got != "C:/x/rtk.exe go test" {
		t.Fatal(got)
	}
	if got := WithPathPS("rtk go test", `C:\a b\rtk.exe`); got != `& "C:/a b/rtk.exe" go test` {
		t.Fatal(got)
	}
}

func TestHookOffPrintsNothing(t *testing.T) {
	var out bytes.Buffer
	Hook(strings.NewReader(`{"tool_name":"Bash","tool_input":{"command":"go test"}}`), &out, t.TempDir(), "claude")
	if out.Len() != 0 {
		t.Fatal(out.String())
	}
}

func TestInstallChecksChecksum(t *testing.T) {
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, _ := zw.Create("rtk.exe")
	w.Write([]byte("binary"))
	zw.Close()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write(buf.Bytes()) }))
	defer srv.Close()
	dir := t.TempDir()
	if err := Install(context.Background(), dir, srv.URL, "00"); err == nil {
		t.Fatal("bad checksum accepted")
	}
	h := sha256.Sum256(buf.Bytes())
	if err := Install(context.Background(), dir, srv.URL, hex.EncodeToString(h[:])); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "tools", "rtk", "rtk.exe")); string(b) != "binary" {
		t.Fatal("not installed")
	}
}
