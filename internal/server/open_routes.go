package server

import (
	"mime"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

// openRoutes opens web links in the computer's own browser, for the window on
// this computer (sign-in pages, for instance). Phones open links themselves.
//
// It also opens a file of the chat with the computer's own program for it (a DWG in
// AutoCAD, for instance), or a folder in the file manager: an upload by its stored
// name, or a file or folder by its full path.
type openRoutes struct {
	auth   *authRoutes
	assets string
	// start opens a file or address with the program the system has for it (tests replace it).
	start func(target string) error
}

func (o *openRoutes) register(mux *http.ServeMux) {
	mux.Handle("POST /api/open", o.auth.RequireUser(http.HandlerFunc(o.open)))
	mux.Handle("POST /api/open-file", o.auth.RequireUser(http.HandlerFunc(o.openFile)))
	mux.Handle("POST /api/fs/stat", o.auth.RequireUser(http.HandlerFunc(o.stat)))
	mux.Handle("GET /api/fs/media", o.auth.RequireUser(http.HandlerFunc(o.media)))
}

// statEntry is what /api/fs/stat says of a path that exists.
type statEntry struct {
	Path  string `json:"path"`
	Kind  string `json:"kind"` // "file" or "dir"
	Size  int64  `json:"size"`
	MTime int64  `json:"mtime"` // ms
}

// stat says which of the paths a chat names exist, and whether each is a file or a folder:
// the agent's files become cards and its folders links. Paths that are missing or not
// absolute are left out of the answer.
func (o *openRoutes) stat(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Paths []string `json:"paths"`
	}
	if !readJSON(w, r, &body, 64<<10) {
		return
	}
	if len(body.Paths) > 100 {
		body.Paths = body.Paths[:100]
	}
	out := []statEntry{}
	for _, p := range body.Paths {
		if !filepath.IsAbs(p) {
			continue
		}
		fi, err := os.Stat(filepath.Clean(p))
		if err != nil {
			continue
		}
		e := statEntry{Path: p, Kind: "file", Size: fi.Size(), MTime: fi.ModTime().UnixMilli()}
		if fi.IsDir() {
			e.Kind, e.Size = "dir", 0
		} else if !fi.Mode().IsRegular() {
			continue
		}
		out = append(out, e)
	}
	writeJSON(w, http.StatusOK, map[string]any{"entries": out})
}

// previewTypes are the files /api/fs/media serves: pictures, videos, sounds and PDFs, nothing else.
var previewTypes = map[string]string{
	".png": "image/png", ".jpg": "image/jpeg", ".jpeg": "image/jpeg", ".gif": "image/gif", ".webp": "image/webp",
	".bmp": "image/bmp", ".avif": "image/avif", ".ico": "image/x-icon",
	".mp4": "video/mp4", ".m4v": "video/mp4", ".webm": "video/webm", ".mov": "video/quicktime", ".ogv": "video/ogg",
	".mp3": "audio/mpeg", ".wav": "audio/wav", ".ogg": "audio/ogg", ".oga": "audio/ogg", ".m4a": "audio/mp4", ".flac": "audio/flac",
	".pdf": "application/pdf",
}

// media serves a picture, video, sound or PDF a chat names by its full path, wherever it is
// (an agent often saves its captures outside the project): the chat's preview cards. Any other
// kind of file is refused, and SVG too (it can carry scripts).
func (o *openRoutes) media(w http.ResponseWriter, r *http.Request) {
	p := r.URL.Query().Get("path")
	ct := previewTypes[strings.ToLower(filepath.Ext(p))]
	if ct == "" || !filepath.IsAbs(p) || strings.ContainsRune(p, 0) || strings.HasPrefix(p, `\\`) || strings.HasPrefix(p, "//") {
		writeCoded(w, http.StatusForbidden, "NOT_MEDIA", "only pictures, videos, sounds and PDFs, by full path")
		return
	}
	f, err := os.Open(filepath.Clean(p))
	if err != nil {
		writeCoded(w, http.StatusNotFound, "NOT_FOUND", "no such file")
		return
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil || !fi.Mode().IsRegular() {
		writeCoded(w, http.StatusNotFound, "NOT_FOUND", "no such file")
		return
	}
	h := w.Header()
	h.Set("Content-Type", ct)
	h.Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; sandbox")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Cache-Control", "private, max-age=300")
	h.Set("Content-Disposition", mime.FormatMediaType("inline", map[string]string{"filename": fi.Name()}))
	http.ServeContent(w, r, "", fi.ModTime(), f)
}

// runnable are the kinds of file that would run as programs rather than open in one:
// those are never opened from here, whatever a message names.
var runnable = map[string]bool{
	".exe": true, ".com": true, ".bat": true, ".cmd": true, ".ps1": true, ".psm1": true, ".vbs": true, ".vbe": true,
	".js": true, ".jse": true, ".wsf": true, ".wsh": true, ".msi": true, ".msp": true, ".scr": true, ".pif": true,
	".lnk": true, ".url": true, ".hta": true, ".cpl": true, ".jar": true, ".reg": true, ".appref-ms": true, ".application": true,
	".sh": true, ".py": true, ".pyw": true, ".dll": true, ".sys": true, ".inf": true, ".msc": true, ".gadget": true, ".scf": true,
}

func (o *openRoutes) openFile(w http.ResponseWriter, r *http.Request) {
	if !isLoopback(r) {
		writeError(w, http.StatusForbidden, "only on this computer")
		return
	}
	var body struct {
		Asset string `json:"asset"`
		Path  string `json:"path"`
	}
	if !readJSON(w, r, &body, 8192) {
		return
	}
	var p string
	switch {
	case body.Asset != "":
		if o.assets == "" || !(fileName.MatchString(body.Asset) || assetName.MatchString(body.Asset)) {
			writeError(w, http.StatusBadRequest, "not an upload")
			return
		}
		p = filepath.Join(o.assets, body.Asset)
	case filepath.IsAbs(body.Path):
		p = filepath.Clean(body.Path)
	default:
		writeError(w, http.StatusBadRequest, "a full path is needed")
		return
	}
	if runnable[strings.ToLower(filepath.Ext(p))] {
		writeCoded(w, http.StatusForbidden, "RUNNABLE", "programs and scripts are not opened from the chat")
		return
	}
	// A folder opens in the file manager.
	if fi, err := os.Stat(p); err != nil || !(fi.Mode().IsRegular() || fi.IsDir()) {
		writeCoded(w, http.StatusNotFound, "NO_FILE", "the file is not on this computer")
		return
	}
	start := o.start
	if start == nil {
		start = systemOpen
	}
	if err := start(p); err != nil {
		writeError(w, http.StatusInternalServerError, "no program opened it")
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// systemOpen opens a file or address with the program the system has for it.
func systemOpen(target string) error {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", target)
	case "darwin":
		cmd = exec.Command("open", target)
	default:
		cmd = exec.Command("xdg-open", target)
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	go cmd.Wait()
	return nil
}

func (o *openRoutes) open(w http.ResponseWriter, r *http.Request) {
	if !isLoopback(r) {
		writeError(w, http.StatusForbidden, "only on this computer")
		return
	}
	var body struct {
		URL string `json:"url"`
	}
	if !readJSON(w, r, &body, 8192) {
		return
	}
	u, err := url.Parse(body.URL)
	if err != nil || (u.Scheme != "https" && !(u.Scheme == "http" && (u.Hostname() == "localhost" || u.Hostname() == "127.0.0.1"))) || u.Host == "" {
		writeError(w, http.StatusBadRequest, "only web addresses")
		return
	}
	if err := systemOpen(u.String()); err != nil {
		writeError(w, http.StatusInternalServerError, "could not open the browser")
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}
