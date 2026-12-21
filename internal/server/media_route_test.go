package server

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"testing"
)

func TestMediaRoute(t *testing.T) {
	dir := t.TempDir()
	png := filepath.Join(dir, "Piede.png")
	os.WriteFile(png, []byte("\x89PNG\r\n"), 0o600)
	os.WriteFile(filepath.Join(dir, "segreto.txt"), []byte("x"), 0o600)
	os.WriteFile(filepath.Join(dir, "a.svg"), []byte("<svg/>"), 0o600)
	o := &openRoutes{}
	get := func(p string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		o.media(rec, httptest.NewRequest(http.MethodGet, "/api/fs/media?path="+url.QueryEscape(p), nil))
		return rec
	}
	if rec := get(png); rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != "image/png" {
		t.Fatalf("png: %d %q", rec.Code, rec.Header().Get("Content-Type"))
	}
	for name, p := range map[string]string{
		"text":     filepath.Join(dir, "segreto.txt"),
		"svg":      filepath.Join(dir, "a.svg"),
		"relative": "Piede.png",
	} {
		if rec := get(p); rec.Code != http.StatusForbidden {
			t.Errorf("%s: %d", name, rec.Code)
		}
	}
	if rec := get(filepath.Join(dir, "manca.mp4")); rec.Code != http.StatusNotFound {
		t.Errorf("missing: %d", rec.Code)
	}
	if rec := get(dir + string(filepath.Separator) + "x.png" + string(filepath.Separator)); rec.Code == http.StatusOK {
		t.Errorf("odd path served")
	}
}
