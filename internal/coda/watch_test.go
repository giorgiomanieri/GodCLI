package coda

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// TestSignature checks which changes of the queue folder change its fingerprint.
func TestSignature(t *testing.T) {
	cases := []struct {
		name   string
		change func(t *testing.T, dir string)
		moves  bool
	}{
		{"a session file written", func(t *testing.T, dir string) { writeFile(t, filepath.Join(dir, "s1.json"), `{"nome":"B"}`) }, true},
		{"a new session file", func(t *testing.T, dir string) { writeFile(t, filepath.Join(dir, "s2.json"), `{}`) }, true},
		{"the project file", func(t *testing.T, dir string) { writeFile(t, filepath.Join(dir, ProjectFile), `{}`) }, true},
		{"a hidden item", func(t *testing.T, dir string) { writeFile(t, hiddenPath(dir), `{"s1":["x"]}`) }, true},
		{"a session file removed", func(t *testing.T, dir string) { os.Remove(filepath.Join(dir, "s1.json")) }, true},
		{"a file that is not JSON", func(t *testing.T, dir string) { writeFile(t, filepath.Join(dir, "notes.txt"), "x") }, false},
		{"a file with a bad name", func(t *testing.T, dir string) { writeFile(t, filepath.Join(dir, "..x.json"), "{}") }, false},
		{"a JSON file in a subfolder", func(t *testing.T, dir string) { writeFile(t, filepath.Join(dir, "sub", "s3.json"), "{}") }, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			project := t.TempDir()
			dir := Dir(project)
			writeFile(t, filepath.Join(dir, "s1.json"), `{"nome":"A"}`)
			before := Signature(project)
			if before == "" {
				t.Fatal("no signature for a queue folder")
			}
			// Make sure a rewrite gets another time even on a coarse clock.
			old := time.Now().Add(-time.Hour)
			os.Chtimes(filepath.Join(dir, "s1.json"), old, old)
			before = Signature(project)
			c.change(t, dir)
			if moved := Signature(project) != before; moved != c.moves {
				t.Fatalf("signature changed: %v, want %v", moved, c.moves)
			}
		})
	}
}

func TestSignatureWithoutQueue(t *testing.T) {
	for _, project := range []string{t.TempDir(), "relative/path", `\\server\share`} {
		if s := Signature(project); s != "" {
			t.Fatalf("%q: %q", project, s)
		}
	}
}

func TestRequest(t *testing.T) {
	cases := []struct {
		action string
		task   Task
		want   string
		ok     bool
	}{
		{"pause", Task{ID: "c1", Text: " fix   the menu "}, "[GodCLI queue] pause task c1: «fix the menu»", true},
		{"resume", Task{ID: "c-2", Text: "x"}, "[GodCLI queue] resume task c-2: «x»", true},
		{"stop", Task{ID: "c1"}, "", false},
		{"pause", Task{ID: "c 1"}, "", false},
		{"pause", Task{ID: "../x"}, "", false},
	}
	for _, c := range cases {
		got, err := Request(c.action, c.task)
		if (err == nil) != c.ok || got != c.want {
			t.Fatalf("%s %+v: %q %v", c.action, c.task, got, err)
		}
	}
}

func TestTaskOf(t *testing.T) {
	project := t.TempDir()
	writeFile(t, filepath.Join(Dir(project), "s1.json"), `{"compiti":[{"id":"c1","testo":"menu","stato":"inPausa"}]}`)
	if task, ok := TaskOf(project, "s1", "c1"); !ok || task.Text != "menu" || task.State != Paused {
		t.Fatalf("c1: %+v %v", task, ok)
	}
	for _, c := range [][2]string{{"s1", "c9"}, {"s2", "c1"}, {"../s1", "c1"}} {
		if _, ok := TaskOf(project, c[0], c[1]); ok {
			t.Fatalf("%v found", c)
		}
	}
}

// TestWatcher checks that only later changes of a watched project are
// reported, and that a project not asked for in TTL is forgotten.
func TestWatcher(t *testing.T) {
	sigs := map[string]string{}
	var got []string
	w := NewWatcher(func(p string) { got = append(got, p) })
	w.sig = func(p string) string { return sigs[p] }
	now := time.Unix(1000, 0)
	w.now = func() time.Time { return now }
	a, b := filepath.Join(t.TempDir(), "a"), filepath.Join(t.TempDir(), "b")
	sigs[a], sigs[b] = "1", "1"
	w.Watch(a)
	w.Watch(b)
	w.Watch("not/absolute")
	steps := []struct {
		name    string
		do      func()
		changed []string
	}{
		{"nothing changed", func() {}, nil},
		{"a changes", func() { sigs[a] = "2" }, []string{a}},
		{"reported once", func() {}, nil},
		{"b's folder goes away", func() { sigs[b] = "" }, []string{b}},
		{"a asked again, later past b's TTL", func() { now = now.Add(time.Minute); w.Watch(a); now = now.Add(90 * time.Second); sigs[b] = "3" }, nil},
		{"a still watched", func() { sigs[a] = "4" }, []string{a}},
	}
	for _, s := range steps {
		s.do()
		got = nil
		changed := w.Check()
		if len(changed) != len(s.changed) || len(got) != len(s.changed) {
			t.Fatalf("%s: changed %v (reported %v), want %v", s.name, changed, got, s.changed)
		}
		for i := range changed {
			if changed[i] != s.changed[i] {
				t.Fatalf("%s: changed %v, want %v", s.name, changed, s.changed)
			}
		}
	}
	if w.Watching() != 1 {
		t.Fatalf("watching %d, want 1", w.Watching())
	}
}

func TestWatcherLimit(t *testing.T) {
	w := NewWatcher(nil)
	w.sig = func(string) string { return "" }
	now := time.Unix(1000, 0)
	w.now = func() time.Time { return now }
	root := t.TempDir()
	for i := 0; i < maxWatched+5; i++ {
		now = now.Add(time.Second)
		w.Watch(filepath.Join(root, fmt.Sprintf("p%d", i)))
	}
	if w.Watching() != maxWatched {
		t.Fatalf("watching %d, want %d", w.Watching(), maxWatched)
	}
}
