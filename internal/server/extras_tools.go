package server

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/giorgiomanieri/godcli/internal/catalog"
	"github.com/giorgiomanieri/godcli/internal/chat"
	"github.com/giorgiomanieri/godcli/internal/coda"
	"github.com/giorgiomanieri/godcli/internal/extras"
)

// --- side questions ---

// sideAsk streams the answer as JSON lines: {"type":"text","text":"…"} for each
// piece, then {"type":"done","text":"<whole answer>"} or {"type":"error","error":"…"}.
func (ex *extrasServices) sideAsk(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Provider  string `json:"provider"`
		SessionID string `json:"sessionId"`
		Question  string `json:"question"`
	}
	if !readJSON(w, r, &body, 64<<10) {
		return
	}
	var mu sync.Mutex
	started := false
	flusher, _ := w.(http.Flusher)
	start := func() {
		if started {
			return
		}
		started = true
		h := w.Header()
		h.Set("Content-Type", "application/x-ndjson")
		h.Set("Cache-Control", "no-store")
		h.Set("X-Accel-Buffering", "no")
		w.WriteHeader(http.StatusOK)
	}
	line := func(v any) {
		data, _ := json.Marshal(v)
		w.Write(append(data, '\n'))
		if flusher != nil {
			flusher.Flush()
		}
	}
	answer, err := ex.side.Ask(r.Context(), body.Provider, body.SessionID, body.Question, func(s string) {
		mu.Lock()
		defer mu.Unlock()
		start()
		line(map[string]string{"type": "text", "text": s})
	})
	mu.Lock()
	defer mu.Unlock()
	if err != nil && !started {
		extrasFail(w, err)
		return
	}
	start()
	if err != nil {
		line(map[string]string{"type": "error", "error": err.Error()})
		return
	}
	line(map[string]string{"type": "done", "text": answer})
}

// --- voice ---

// voiceCtx marks what a phone asks (through the tunnel): the voice provider
// it sets up or calls may not be on this computer or its network.
func voiceCtx(r *http.Request) context.Context {
	if fromTunnel(r) {
		return extras.FromRemote(r.Context())
	}
	return r.Context()
}

func (ex *extrasServices) voiceGet(w http.ResponseWriter, r *http.Request) {
	c, err := ex.voice.Get(r.Context(), extrasUser(r))
	if err != nil {
		extrasFail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, c)
}

func (ex *extrasServices) voicePut(w http.ResponseWriter, r *http.Request) {
	var p extras.VoicePatch
	if !readJSON(w, r, &p, 16<<10) {
		return
	}
	c, err := ex.voice.Update(voiceCtx(r), extrasUser(r), p)
	if err != nil {
		extrasFail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, c)
}

func (ex *extrasServices) voiceTest(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(voiceCtx(r), 20*time.Second)
	defer cancel()
	writeJSON(w, http.StatusOK, ex.voice.Test(ctx, extrasUser(r)))
}

// voiceTranscribe reads a recording as multipart/form-data field "file".
func (ex *extrasServices) voiceTranscribe(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, extras.MaxAudio+(1<<20))
	mr, err := r.MultipartReader()
	if err != nil {
		extrasCode(w, http.StatusBadRequest, "INVALID", "send the recording as multipart field \"file\"")
		return
	}
	for {
		part, err := mr.NextPart()
		if err != nil {
			extrasCode(w, http.StatusBadRequest, "INVALID", "send the recording as multipart field \"file\"")
			return
		}
		if part.FormName() != "file" {
			part.Close()
			continue
		}
		audio, err := io.ReadAll(io.LimitReader(part, extras.MaxAudio+1))
		if err != nil {
			extrasCode(w, http.StatusBadRequest, "INVALID", "the recording could not be read")
			return
		}
		if len(audio) > extras.MaxAudio {
			extrasCode(w, http.StatusRequestEntityTooLarge, "AUDIO_TOO_LARGE", "the recording is larger than 25 MB")
			return
		}
		ctx, cancel := context.WithTimeout(voiceCtx(r), 2*time.Minute)
		defer cancel()
		text, err := ex.voice.Transcribe(ctx, extrasUser(r), part.FileName(), part.Header.Get("Content-Type"), audio)
		if err != nil {
			extrasFail(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]string{"text": text})
		return
	}
}

func (ex *extrasServices) voiceSpeech(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Text string `json:"text"`
	}
	if !readJSON(w, r, &body, 64<<10) {
		return
	}
	ctx, cancel := context.WithTimeout(voiceCtx(r), 2*time.Minute)
	defer cancel()
	resp, err := ex.voice.Speak(ctx, extrasUser(r), body.Text)
	if err != nil {
		extrasFail(w, err)
		return
	}
	defer resp.Body.Close()
	ct := resp.Header.Get("Content-Type")
	if !strings.HasPrefix(ct, "audio/") {
		ct = "application/octet-stream"
	}
	w.Header().Set("Content-Type", ct)
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	_, _ = io.Copy(w, io.LimitReader(resp.Body, 20<<20))
}

// --- work queue ---

type codaEntry struct {
	coda.Entry
	// Provider and Title are those of the session the file belongs to ("" if unknown).
	Provider string `json:"provider"`
	Title    string `json:"title"`
}

type codaProject struct {
	Path      string              `json:"path"`
	Name      string              `json:"name"`
	UpdatedAt string              `json:"updatedAt"`
	User      []string            `json:"user"`
	Later     map[string][]string `json:"later"`
	Entries   []codaEntry         `json:"entries"`
}

const codaMaxProjects = 100

func (ex *extrasServices) codaList(w http.ResponseWriter, r *http.Request) {
	projects, err := ex.projects(r.Context())
	if err != nil {
		extrasFail(w, err)
		return
	}
	if len(projects) > codaMaxProjects {
		projects = projects[:codaMaxProjects]
	}
	out := []codaProject{}
	for _, p := range projects {
		snap, err := coda.Read(p.Path)
		if err != nil || snap == nil {
			continue
		}
		known := map[string]catalog.Session{}
		if list, err := ex.sessionsOf(r.Context(), p.Path); err == nil {
			for _, s := range list {
				known[s.ID] = s
			}
		}
		cp := codaProject{Path: p.Path, Name: p.Name, UpdatedAt: snap.UpdatedAt, User: snap.User, Later: snap.Later, Entries: []codaEntry{}}
		for _, e := range coda.Unify(snap.Entries, func(e coda.Entry) string { return codaName(e, known) }) {
			e.Name = codaName(e, known)
			ce := codaEntry{Entry: e}
			if s, ok := known[e.SessionID]; ok {
				ce.Provider, ce.Title = s.Provider, s.Title
			}
			cp.Entries = append(cp.Entries, ce)
		}
		out = append(out, cp)
	}
	writeJSON(w, http.StatusOK, map[string]any{"projects": out})
}

// codaProjectOf returns the project as the catalog knows it: the only folders whose queue may be touched.
func (ex *extrasServices) codaProjectOf(ctx context.Context, path string) (string, bool) {
	if path == "" {
		return "", false
	}
	list, err := ex.projects(ctx)
	if err != nil {
		return "", false
	}
	for _, p := range list {
		if p.Path == path {
			return p.Path, extras.LocalDir(p.Path) == nil
		}
	}
	return "", false
}

func (ex *extrasServices) codaTask(w http.ResponseWriter, r *http.Request) {
	var body struct {
		ProjectPath string `json:"projectPath"`
		SessionID   string `json:"sessionId"`
		TaskID      string `json:"taskId"`
		Action      string `json:"action"`
	}
	if !readJSON(w, r, &body, 8<<10) {
		return
	}
	project, ok := ex.codaProjectOf(r.Context(), body.ProjectPath)
	if !ok {
		extrasCode(w, http.StatusNotFound, "PROJECT_NOT_FOUND", "project not found")
		return
	}
	text, err := coda.Command(body.Action, body.TaskID)
	if err != nil {
		extrasFail(w, err)
		return
	}
	provider := ""
	if list, err := ex.sessionsOf(r.Context(), project); err == nil {
		for _, s := range list {
			if s.ID == body.SessionID {
				provider = s.Provider
			}
		}
	}
	if provider == "" {
		extrasCode(w, http.StatusNotFound, "SESSION_NOT_FOUND", "the session that owns this task is not known")
		return
	}
	if !coda.HasTask(project, body.SessionID, body.TaskID) {
		extrasCode(w, http.StatusNotFound, "TASK_NOT_FOUND", "the session's queue has no task with this id")
		return
	}
	if ex.sender == nil {
		extrasCode(w, http.StatusServiceUnavailable, "CHAT_UNAVAILABLE", "the chat is not available")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 90*time.Second)
	defer cancel()
	ex.activity.Sent(extras.Key{Provider: provider, Session: body.SessionID})
	if _, _, err := ex.sender.Send(ctx, chat.SendRequest{Provider: provider, SessionID: body.SessionID, Cwd: project, Text: text}); err != nil {
		extrasCode(w, http.StatusConflict, "SEND_FAILED", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "message": text})
}

func (ex *extrasServices) codaHide(w http.ResponseWriter, r *http.Request) {
	var body struct {
		ProjectPath string `json:"projectPath"`
		Source      string `json:"source"`
		Item        string `json:"item"`
	}
	if !readJSON(w, r, &body, 8<<10) {
		return
	}
	project, ok := ex.codaProjectOf(r.Context(), body.ProjectPath)
	if !ok {
		extrasCode(w, http.StatusNotFound, "PROJECT_NOT_FOUND", "project not found")
		return
	}
	if err := coda.Hide(project, body.Source, body.Item); err != nil {
		extrasFail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

var errNoBearer = errors.New("missing bearer")
