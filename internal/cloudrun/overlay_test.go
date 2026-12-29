package cloudrun

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
)

func TestGlobRE(t *testing.T) {
	for _, c := range []struct {
		p, name string
		want    bool
	}{
		{"Assets/Regole/*.cs", "Assets/Regole/A.cs", true}, {"Assets/Regole/*.cs", "Assets/Regole/x/A.cs", false},
		{"Assets/Regole/*.cs", "Assets/Vista/A.cs", false}, {"src/**", "src/a/b.txt", true}, {"src/**/*.go", "src/a.go", true},
		{"src/**/*.go", "src/a/b/c.go", true}, {"prova/tutte.sh", "prova/tutte.sh", true}, {"prova/tutte.sh", "prova/tuttexsh", false},
		{"prova", "prova/a.sh", true}, {"prova", "provate/a.sh", false}, {"a?.txt", "ab.txt", true}, {"a?.txt", "a/.txt", false},
	} {
		if got := globRE(c.p).MatchString(c.name); got != c.want {
			t.Errorf("%s on %s: %v", c.p, c.name, got)
		}
	}
}

// A change kept in a folder git ignores is tested in place, and only its approved files go.
func TestOverlay(t *testing.T) {
	w := newWorld(t)
	ctx := context.Background()
	put(t, w.project, ".gitignore", "/shots/\n")
	put(t, w.project, "shots/1/file/src/a.txt", "changed\r\n")
	put(t, w.project, "shots/1/file/src/new/c.txt", "new\n")
	put(t, w.project, "shots/1/file/secret/key.txt", "not for the cloud\n")
	put(t, w.project, "shots/1/file/photo.png", "x")
	p := Project{Path: w.project, Files: []string{"src/**", "nothing/here/*.cs"}}
	got, _, laid, err := w.s.snapshot(ctx, w.project, p, nil, []string{"shots/1/file"})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 3 || string(got["src/a.txt"]) != "changed\n" || string(got["src/new/c.txt"]) != "new\n" || string(got["src/deep/b.txt"]) != "b\n" {
		t.Fatalf("%q", got)
	}
	if len(laid) != 1 || laid[0] != "shots/1/file/ (2 files, 2 not approved and left out)" {
		t.Fatal(laid)
	}
	put(t, w.project, "shots/2/file/src/k.txt", "key AKIA"+strings.Repeat("A", 16)+"\n")
	put(t, w.project, "shots/3/photo.png", "x")
	put(t, filepath.Dir(w.project), "outside/src/a.txt", "x")
	for _, o := range []string{"shots/2/file", "shots/3", "../outside", ".", filepath.Join(filepath.Dir(w.project), "outside"), "missing"} {
		if _, _, _, err := w.s.snapshot(ctx, w.project, p, nil, []string{o}); err == nil {
			t.Errorf("%s was accepted", o)
		}
	}
}
