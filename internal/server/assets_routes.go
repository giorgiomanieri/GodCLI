package server

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"time"
)

// MaxAssetBytes is the largest image the chat takes.
const MaxAssetBytes = 10 << 20

var assetTypes = map[string]string{"image/png": ".png", "image/jpeg": ".jpg", "image/webp": ".webp", "image/gif": ".gif"}

var assetName = regexp.MustCompile(`^[0-9]{13}-[0-9a-f]{16}\.(png|jpg|webp|gif)$`)

type assetRoutes struct {
	auth *authRoutes
	dir  string
}

func (a *assetRoutes) register(mux *http.ServeMux) {
	mux.Handle("POST /api/assets", a.auth.RequireUser(http.HandlerFunc(a.upload)))
	mux.Handle("GET /api/assets/{name}", a.auth.RequireUser(http.HandlerFunc(a.get)))
}

func (a *assetRoutes) upload(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, MaxAssetBytes+64<<10)
	file, _, err := r.FormFile("file")
	if err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			writeError(w, http.StatusRequestEntityTooLarge, "the image is larger than 10 MB")
			return
		}
		writeError(w, http.StatusBadRequest, "send the image in the field \"file\"")
		return
	}
	defer file.Close()
	head := make([]byte, 512)
	n, _ := io.ReadFull(file, head)
	mediaType := http.DetectContentType(head[:n])
	ext, ok := assetTypes[mediaType]
	if !ok {
		writeError(w, http.StatusUnsupportedMediaType, "only PNG, JPEG, WebP and GIF images")
		return
	}
	if err := os.MkdirAll(a.dir, 0o700); err != nil {
		writeError(w, http.StatusInternalServerError, "could not save the image")
		return
	}
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	name := strconv.FormatInt(time.Now().UnixMilli(), 10) + "-" + hex.EncodeToString(b) + ext
	path := filepath.Join(a.dir, name)
	out, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not save the image")
		return
	}
	_, err = io.Copy(out, io.MultiReader(bytesReader(head[:n]), io.LimitReader(file, MaxAssetBytes)))
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		os.Remove(path)
		writeError(w, http.StatusInternalServerError, "could not save the image")
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"name": name, "path": filepath.ToSlash(path), "url": "/api/assets/" + name, "mediaType": mediaType})
}

func (a *assetRoutes) get(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	if !assetName.MatchString(name) {
		writeError(w, http.StatusNotFound, "not found")
		return
	}
	w.Header().Set("Cache-Control", "private, max-age=86400")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	http.ServeFile(w, r, filepath.Join(a.dir, name))
}

type byteReader struct {
	b []byte
}

func (r *byteReader) Read(p []byte) (int, error) {
	if len(r.b) == 0 {
		return 0, io.EOF
	}
	n := copy(p, r.b)
	r.b = r.b[n:]
	return n, nil
}

func bytesReader(b []byte) io.Reader { return &byteReader{b} }
