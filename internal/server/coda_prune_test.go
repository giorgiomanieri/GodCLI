package server

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/giorgiomanieri/godcli/internal/catalog"
	"github.com/giorgiomanieri/godcli/internal/chat"
	"github.com/giorgiomanieri/godcli/internal/coda"
)

func TestCodaPrunesOrphanFiles(t *testing.T) {
	project := t.TempDir()
	dir := coda.Dir(project)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	stale := `{"compiti":[{"id":"c1","testo":"x","stato":"inCorso"}]}`
	put := `{"compiti":[{"id":"c1","testo":"x","stato":"inCoda"}]}`
	files := []struct {
		name, body string
		age        time.Duration
		kept       bool
	}{
		{"free", stale, 48 * time.Hour, false},
		{"fresh", stale, time.Hour, true},
		{"running", stale, 48 * time.Hour, true},
		{"putoff", put, 48 * time.Hour, true},
		{"archived", put, 48 * time.Hour, false},
		{"unknown", put, 48 * time.Hour, true},
		{"gone", put, 8 * 24 * time.Hour, false},
		{"progetto", `{}`, 30 * 24 * time.Hour, true},
	}
	for _, f := range files {
		path := filepath.Join(dir, f.name+".json")
		os.WriteFile(path, []byte(f.body), 0o644)
		when := time.Now().Add(-f.age)
		os.Chtimes(path, when, when)
	}
	cr := &codaRoutes{live: func() []chat.SessionActivity { return []chat.SessionActivity{{SessionID: "running"}} }}
	cr.prune(project, map[string]catalog.Session{"free": {}, "fresh": {}, "running": {}, "putoff": {}, "archived": {Archived: true}})
	for _, f := range files {
		_, err := os.Stat(filepath.Join(dir, f.name+".json"))
		if (err == nil) != f.kept {
			t.Errorf("%s: kept %v, want %v", f.name, err == nil, f.kept)
		}
	}
}
