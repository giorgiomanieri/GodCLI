package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/giorgiomanieri/godcli/internal/chromeext"
)

// fakeExtension speaks as files/background.js does, with one blank tab.
func fakeExtension(t *testing.T, url, token string) (*websocket.Conn, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	ws, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(url, "http")+extensionPath, &websocket.DialOptions{HTTPHeader: http.Header{"Origin": {chromeext.Origin}}})
	if err != nil {
		return nil, err
	}
	nonce := chromeext.Nonce()
	ws.Write(ctx, websocket.MessageText, []byte(`{"hello":1,"nonce":"`+nonce+`"}`))
	_, data, err := ws.Read(ctx)
	if err != nil {
		return nil, err
	}
	var hi struct{ Proof, Nonce, Version string }
	json.Unmarshal(data, &hi)
	if token != "wrong" && (hi.Proof != chromeext.Proof(token, "server", nonce) || hi.Version == "") {
		t.Fatalf("the server did not prove itself: %s", data)
	}
	ws.Write(ctx, websocket.MessageText, []byte(`{"proof":"`+chromeext.Proof(token, "extension", hi.Nonce)+`"}`))
	go func() {
		for {
			_, data, err := ws.Read(context.Background())
			if err != nil {
				return
			}
			var m struct {
				Ch  string
				Msg struct {
					ID     int64
					Method string
				}
			}
			json.Unmarshal(data, &m)
			if m.Msg.ID == 0 {
				continue
			}
			result := "{}"
			switch m.Msg.Method {
			case "Target.getTargets":
				result = `{"targetInfos":[{"targetId":"7","type":"page","url":"https://posta.example/","title":"Posta"}]}`
			case "Target.attachToTarget":
				result = `{"sessionId":"7"}`
			}
			id, _ := json.Marshal(m.Msg.ID)
			ws.Write(context.Background(), websocket.MessageText, []byte(`{"ch":"`+m.Ch+`","msg":{"id":`+string(id)+`,"result":`+result+`}}`))
		}
	}()
	return ws, nil
}

func waitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for range 100 {
		if ok() {
			return
		}
		time.Sleep(30 * time.Millisecond)
	}
	t.Fatal(what)
}

func TestExtensionConnectsAndServesSessions(t *testing.T) {
	e := newBrowserEnv(t)
	e.b.port, e.b.cur.Enabled = 3021, true
	if rec := e.tool("browser_create_session", `{"chrome":true}`, nil); rec.Code != 409 || browserCode(rec) != "CHROME_NOT_CONNECTED" {
		t.Fatalf("without extension: %d %s", rec.Code, rec.Body)
	}
	if rec := e.req("POST", "/api/browser/extension", "{}", nil); rec.Code != 200 {
		t.Fatalf("install: %d %s", rec.Code, rec.Body)
	}
	token := chromeext.Token(e.dataDir)
	if len(token) != 64 {
		t.Fatalf("token %q", token)
	}
	if _, err := os.Stat(filepath.Join(chromeext.Dir(e.dataDir), "_locales", "it", "messages.json")); err != nil {
		t.Fatal(err)
	}
	if err := chromeext.Install(e.dataDir, 3022); err != nil || chromeext.Token(e.dataDir) != token {
		t.Fatalf("an update changed the secret: %v", err)
	}
	srv := httptest.NewServer(e.h)
	defer srv.Close()

	// Another secret: refused, and nothing is connected.
	if _, err := fakeExtension(t, srv.URL, "wrong"); err != nil {
		t.Fatal(err)
	}
	time.Sleep(100 * time.Millisecond)
	if e.b.mgr.Bridge.Connected() {
		t.Fatal("an unknown program was taken for the extension")
	}

	ws, err := fakeExtension(t, srv.URL, token)
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, "not connected", e.b.mgr.Bridge.Connected)
	rec := e.tool("browser_create_session", `{"chrome":true}`, nil)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "posta.example") {
		t.Fatalf("create: %d %s", rec.Code, rec.Body)
	}
	if l := e.b.mgr.List(); len(l) != 1 || !l[0].Chrome || l[0].Owner != "claude s1" {
		t.Fatalf("sessions: %+v", l)
	}
	if rec := e.tool("browser_create_session", `{"chrome":true,"profileName":"x"}`, nil); rec.Code != 400 {
		t.Fatalf("with a profile: %d", rec.Code)
	}
	// Chrome closes: its sessions end.
	ws.CloseNow()
	waitFor(t, "the session outlived Chrome", func() bool { return len(e.b.mgr.List()) == 0 && !e.b.mgr.Bridge.Connected() })
}

func TestExtensionConnectionRefusals(t *testing.T) {
	e := newBrowserEnv(t)
	for name, c := range map[string]struct{ origin, remote, forwarded string }{
		"a web page":        {"https://evil.example", "127.0.0.1:5000", ""},
		"another extension": {"chrome-extension://aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", "127.0.0.1:5000", ""},
		"no origin":         {"", "127.0.0.1:5000", ""},
		"another computer":  {chromeext.Origin, "192.168.1.9:5000", ""},
		"a proxy":           {chromeext.Origin, "127.0.0.1:5000", "1.2.3.4"},
	} {
		req := httptest.NewRequest("GET", extensionPath, nil)
		req.RemoteAddr = c.remote
		req.Header.Set("Upgrade", "websocket")
		req.Header.Set("Connection", "Upgrade")
		if c.origin != "" {
			req.Header.Set("Origin", c.origin)
		}
		if c.forwarded != "" {
			req.Header.Set("X-Forwarded-For", c.forwarded)
		}
		rec := httptest.NewRecorder()
		e.h.ServeHTTP(rec, req)
		if rec.Code != 403 {
			t.Errorf("%s: %d", name, rec.Code)
		}
	}
	if rec := e.fromPhone("POST", "/api/browser/extension", "{}"); rec.Code != 404 {
		t.Errorf("install from a phone: %d", rec.Code)
	}
}
