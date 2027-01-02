package server

import (
	"bytes"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// uploadAsset posts one file to the assets route as the composer does.
func uploadAsset(t *testing.T, a *assetRoutes, name string, data []byte) *httptest.ResponseRecorder {
	t.Helper()
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	fw, _ := mw.CreateFormFile("file", name)
	fw.Write(data)
	mw.Close()
	req := httptest.NewRequest(http.MethodPost, "/api/assets", &body)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	rec := httptest.NewRecorder()
	a.upload(rec, req)
	return rec
}

func getAsset(a *assetRoutes, name string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, "/api/assets/"+name, nil)
	req.SetPathValue("name", name)
	rec := httptest.NewRecorder()
	a.get(rec, req)
	return rec
}

func TestAssetUpload(t *testing.T) {
	defer func(n int64) { maxAssetBytes = n }(maxAssetBytes)
	maxAssetBytes = 1 << 20
	png := append([]byte("\x89PNG\r\n\x1a\n"), make([]byte, 64)...)
	cases := []struct {
		name, file string
		data       []byte
		status     int
		mediaType  string
		// stored is a pattern of the stored name.
		stored string
	}{
		{"image keeps its kind", "shot.png", png, 200, "image/png", `^\d{13}-[0-9a-f]{16}\.png$`},
		{"image under another name", "shot.pdf", png, 200, "image/png", `^\d{13}-[0-9a-f]{16}\.png$`},
		{"pdf", "Relazione finale.pdf", []byte("%PDF-1.4 x"), 200, "application/pdf", `^\d{13}-[0-9a-f]{16}-Relazione_finale\.pdf$`},
		{"text", "note.txt", []byte("hello"), 200, "text/plain", `^\d{13}-[0-9a-f]{16}-note\.txt$`},
		{"unsafe name", `..\..\evil<>.html`, []byte("<html>"), 200, "text/html", `^\d{13}-[0-9a-f]{16}-evil_\.html$`},
		{"no name left", "???", []byte("x"), 200, "text/plain; charset=utf-8", `^\d{13}-[0-9a-f]{16}-file$`},
		{"long name keeps extension", strings.Repeat("a", 300) + ".csv", []byte("a,b"), 200, "text/csv", `^\d{13}-[0-9a-f]{16}-a{96}\.csv$`},
		{"too big", "big.bin", make([]byte, 1<<20+1), http.StatusRequestEntityTooLarge, "", ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			a := &assetRoutes{dir: t.TempDir()}
			rec := uploadAsset(t, a, c.file, c.data)
			if rec.Code != c.status {
				t.Fatalf("status %d: %s", rec.Code, rec.Body)
			}
			if c.status != 200 {
				if entries, _ := os.ReadDir(a.dir); len(entries) != 0 {
					t.Fatalf("left %d files behind", len(entries))
				}
				return
			}
			var got struct {
				Name, Path, URL, MediaType, OriginalName string
				Size                                     int64
			}
			json.Unmarshal(rec.Body.Bytes(), &got)
			if !regexpMatch(c.stored, got.Name) || got.MediaType != c.mediaType || got.Size != int64(len(c.data)) || got.OriginalName != filepath.Base(c.file) {
				t.Fatalf("got %+v", got)
			}
			if filepath.Dir(filepath.FromSlash(got.Path)) != a.dir {
				t.Fatalf("stored outside the folder: %s", got.Path)
			}
			back := getAsset(a, got.Name)
			if back.Code != 200 || !bytes.Equal(back.Body.Bytes(), c.data) {
				t.Fatalf("served %d", back.Code)
			}
			if back.Header().Get("X-Content-Type-Options") != "nosniff" {
				t.Fatal("no nosniff")
			}
			if strings.HasPrefix(c.mediaType, "image/") {
				if back.Header().Get("Content-Disposition") != "" {
					t.Fatal("an image is served as a download")
				}
			} else if !strings.HasPrefix(back.Header().Get("Content-Disposition"), "attachment") || back.Header().Get("Content-Type") != "application/octet-stream" {
				t.Fatalf("a file is not served as a download: %v", back.Header())
			}
		})
	}
}

func TestAssetGetRefusesOtherNames(t *testing.T) {
	a := &assetRoutes{dir: t.TempDir()}
	os.WriteFile(filepath.Join(a.dir, "secret.txt"), []byte("x"), 0o600)
	for _, name := range []string{"secret.txt", "..", "1734567890123-0123456789abcdef-", "1734567890123-0123456789abcdef-a/b", "1734567890123-0123456789abcdef-missing.txt"} {
		if rec := getAsset(a, name); rec.Code != http.StatusNotFound {
			t.Fatalf("%q: %d", name, rec.Code)
		}
	}
}

func regexpMatch(pattern, s string) bool {
	ok, _ := regexp.MatchString(pattern, s)
	return ok
}
