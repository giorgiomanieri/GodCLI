package server

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestOpenFile(t *testing.T) {
	assets := t.TempDir()
	up := "1797869127219-b12eeef8929372d4-pianta.dwg"
	os.WriteFile(filepath.Join(assets, up), []byte("x"), 0o600)
	other := filepath.Join(t.TempDir(), "disegno.dwg")
	os.WriteFile(other, []byte("x"), 0o600)
	prog := filepath.Join(t.TempDir(), "setup.exe")
	os.WriteFile(prog, []byte("x"), 0o600)

	var opened []string
	o := &openRoutes{assets: assets, start: func(p string) error { opened = append(opened, p); return nil }}
	call := func(body, remote string) int {
		req := httptest.NewRequest(http.MethodPost, "/api/open-file", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.RemoteAddr = remote
		rec := httptest.NewRecorder()
		o.openFile(rec, req)
		return rec.Code
	}
	js := func(s string) string { return strings.ReplaceAll(s, `\`, `\\`) }
	local := "127.0.0.1:5000"
	cases := []struct {
		name, body, remote string
		code               int
	}{
		{"upload", `{"asset":"` + up + `"}`, local, http.StatusOK},
		{"full path", `{"path":"` + js(other) + `"}`, local, http.StatusOK},
		{"from another device", `{"asset":"` + up + `"}`, "192.0.2.7:5000", http.StatusForbidden},
		{"a program", `{"path":"` + js(prog) + `"}`, local, http.StatusForbidden},
		{"not an upload name", `{"asset":"..\\..\\x.dwg"}`, local, http.StatusBadRequest},
		{"relative path", `{"path":"disegno.dwg"}`, local, http.StatusBadRequest},
		{"missing", `{"path":"` + js(filepath.Join(assets, "nope.dwg")) + `"}`, local, http.StatusNotFound},
		{"a folder", `{"path":"` + js(assets) + `"}`, local, http.StatusOK},
	}
	for _, c := range cases {
		if got := call(c.body, c.remote); got != c.code {
			t.Errorf("%s: %d, want %d", c.name, got, c.code)
		}
	}
	if len(opened) != 3 || opened[0] != filepath.Join(assets, up) || opened[1] != other || opened[2] != assets {
		t.Fatalf("opened %v", opened)
	}
}

func TestStatPaths(t *testing.T) {
	dir := t.TempDir()
	f := filepath.Join(dir, "offerta.docx")
	os.WriteFile(f, []byte("abc"), 0o600)
	o := &openRoutes{}
	body := `{"paths":["` + strings.ReplaceAll(f, `\`, `\\`) + `","` + strings.ReplaceAll(dir, `\`, `\\`) + `","` + strings.ReplaceAll(filepath.Join(dir, "no.txt"), `\`, `\\`) + `","relativo/x"]}`
	req := httptest.NewRequest(http.MethodPost, "/api/fs/stat", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	o.stat(rec, req)
	got := rec.Body.String()
	if rec.Code != http.StatusOK || !strings.Contains(got, `"kind":"file","size":3`) || !strings.Contains(got, `"kind":"dir"`) || strings.Contains(got, "no.txt") || strings.Contains(got, "relativo") {
		t.Fatalf("%d %s", rec.Code, got)
	}
}
