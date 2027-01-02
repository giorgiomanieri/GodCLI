package server

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io"
	"mime/multipart"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// maxAssetBytes is the largest attachment the chat takes (a variable for the tests).
var maxAssetBytes int64 = 500 << 20

var assetTypes = map[string]string{"image/png": ".png", "image/jpeg": ".jpg", "image/webp": ".webp", "image/gif": ".gif"}

// An image is stored as <ms>-<random>.<ext>; any other file as <ms>-<random>-<safe name>,
// so the CLI and the chat can still show the name it had (as CodeCLI names its uploads).
var (
	assetName  = regexp.MustCompile(`^[0-9]{13}-[0-9a-f]{16}\.(png|jpg|webp|gif)$`)
	fileName   = regexp.MustCompile(`^[0-9]{13}-[0-9a-f]{16}-([A-Za-z0-9._-]{1,100})$`)
	unsafeName = regexp.MustCompile(`[^A-Za-z0-9._-]+`)
)

type assetRoutes struct {
	auth *authRoutes
	dir  string
}

func (a *assetRoutes) register(mux *http.ServeMux) {
	mux.Handle("POST /api/assets", a.auth.RequireUser(http.HandlerFunc(a.upload)))
	mux.Handle("GET /api/assets/{name}", a.auth.RequireUser(http.HandlerFunc(a.get)))
}

// safeFileName keeps the letters, digits, dots, dashes and underscores of an uploaded
// file's name (others become "_"), at most 100 characters with the extension kept.
func safeFileName(name string) string {
	name = filepath.Base(strings.ReplaceAll(name, "\\", "/"))
	name = strings.Trim(unsafeName.ReplaceAllString(name, "_"), "._")
	if name == "" {
		return "file"
	}
	if len(name) > 100 {
		ext := filepath.Ext(name)
		if len(ext) > 20 {
			ext = ""
		}
		name = strings.TrimRight(name[:100-len(ext)], "._") + ext
	}
	return name
}

// newAssetName is the name a new attachment is stored under and its type, from the name it
// had and its first bytes.
func newAssetName(original string, head []byte) (name, mediaType string) {
	mediaType = http.DetectContentType(head)
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	name = strconv.FormatInt(time.Now().UnixMilli(), 10) + "-" + hex.EncodeToString(b)
	if ext, ok := assetTypes[mediaType]; ok {
		return name + ext, mediaType
	}
	safe := safeFileName(original)
	return name + "-" + safe, fileMediaType(safe, mediaType)
}

// upload stores one attachment. Images (detected from their bytes) keep their own names and
// type; any other file is taken as data, as CodeCLI does: the agent reads it with its file
// tools, and the chat only offers it for download.
func (a *assetRoutes) upload(w http.ResponseWriter, r *http.Request) {
	part, err := filePart(w, r)
	if err != nil {
		writeError(w, http.StatusBadRequest, "send the file in the field \"file\"")
		return
	}
	defer part.Close()
	original := part.FileName()
	name, mediaType, size, err := storeAsset(a.dir, original, part)
	if errors.Is(err, errTooBig) {
		writeError(w, http.StatusRequestEntityTooLarge, err.Error())
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not save the file")
		return
	}
	path := filepath.Join(a.dir, name)
	writeJSON(w, http.StatusOK, map[string]any{"name": name, "path": filepath.ToSlash(path), "url": "/api/assets/" + name, "mediaType": mediaType, "size": size, "originalName": original})
}

var errTooBig = errors.New("the file is larger than 500 MB")

// filePart is the file of a form, read as it arrives: a large one never waits in memory.
func filePart(w http.ResponseWriter, r *http.Request) (*multipart.Part, error) {
	r.Body = http.MaxBytesReader(w, r.Body, maxAssetBytes+64<<10)
	mr, err := r.MultipartReader()
	if err != nil {
		return nil, err
	}
	for {
		part, err := mr.NextPart()
		if err != nil {
			return nil, err
		}
		if part.FormName() == "file" {
			return part, nil
		}
	}
}

// limitAsset reads at most the largest attachment, then fails with errTooBig.
type limitAsset struct {
	r    io.Reader
	read int64
}

func (l *limitAsset) Read(p []byte) (int, error) {
	n, err := l.r.Read(p)
	l.read += int64(n)
	var tooBig *http.MaxBytesError
	if l.read > maxAssetBytes || errors.As(err, &tooBig) {
		return 0, errTooBig
	}
	return n, err
}

// storeAsset writes an attachment under a new name; nothing stays of one that fails.
func storeAsset(dir, original string, r io.Reader) (name, mediaType string, size int64, err error) {
	r = &limitAsset{r: r}
	head := make([]byte, 512)
	n, err := io.ReadFull(r, head)
	if err != nil && err != io.EOF && err != io.ErrUnexpectedEOF {
		return "", "", 0, err
	}
	name, mediaType = newAssetName(original, head[:n])
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", "", 0, err
	}
	path := filepath.Join(dir, name)
	out, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return "", "", 0, err
	}
	size, err = io.Copy(out, io.MultiReader(bytes.NewReader(head[:n]), r))
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		os.Remove(path)
		return "", "", 0, err
	}
	return name, mediaType, size, nil
}

// fileTypes are the types of common files, by extension (the system's table differs between machines).
var fileTypes = map[string]string{
	".txt": "text/plain", ".md": "text/markdown", ".csv": "text/csv", ".json": "application/json",
	".pdf": "application/pdf", ".html": "text/html", ".htm": "text/html", ".xml": "application/xml",
	".zip": "application/zip", ".svg": "image/svg+xml", ".doc": "application/msword",
	".docx": "application/vnd.openxmlformats-officedocument.wordprocessingml.document",
	".xlsx": "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet",
}

// fileMediaType is the type of a stored file: from its extension, else what its bytes look like.
func fileMediaType(name, sniffed string) string {
	if t, ok := fileTypes[strings.ToLower(filepath.Ext(name))]; ok {
		return t
	}
	return sniffed
}

// get serves an image to show, or another file only to download: it never renders in the
// app (an uploaded HTML or SVG page cannot run there).
func (a *assetRoutes) get(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if assetName.MatchString(name) {
		w.Header().Set("Cache-Control", "private, max-age=86400")
		http.ServeFile(w, r, filepath.Join(a.dir, name))
		return
	}
	m := fileName.FindStringSubmatch(name)
	if m == nil {
		writeError(w, http.StatusNotFound, "not found")
		return
	}
	f, err := os.Open(filepath.Join(a.dir, name))
	if err != nil {
		writeError(w, http.StatusNotFound, "not found")
		return
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || st.IsDir() {
		writeError(w, http.StatusNotFound, "not found")
		return
	}
	w.Header().Set("Cache-Control", "private, max-age=86400")
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Security-Policy", "sandbox")
	w.Header().Set("Content-Disposition", `attachment; filename="`+m[1]+`"`)
	http.ServeContent(w, r, "", st.ModTime(), f)
}
