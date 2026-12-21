package coda

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestAdoptMovesOldFolder(t *testing.T) {
	project := t.TempDir()
	oldCoda := filepath.Join(project, OldFolder, "coda")
	oldTurn := filepath.Join(project, OldFolder, "turno")
	for _, d := range []string{oldCoda, oldTurn, filepath.Join(oldCoda, "nascoste")} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	write := func(p, s string) {
		if err := os.WriteFile(p, []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(oldCoda, ".gitignore"), "*\n")
	write(filepath.Join(oldCoda, "s1.json"), `{"nome":"uno","compiti":[{"id":"c1","testo":"vecchio","stato":"inCorso"}]}`)
	write(filepath.Join(oldCoda, "nascoste", "voci.json"), `{}`)
	write(filepath.Join(oldTurn, "s1.json"), `{"passi":[{"testo":"passo","stato":"inCorso"}]}`)
	// A newer copy already in the new folder wins over the old one.
	newCoda := Ensure(project)
	write(filepath.Join(oldCoda, "s2.json"), `{"nome":"vecchia"}`)
	time.Sleep(20 * time.Millisecond)
	write(filepath.Join(newCoda, "s2.json"), `{"nome":"nuova"}`)
	// CodeCLI's own things stay.
	write(filepath.Join(project, OldFolder, "altro.txt"), "x")

	snap, err := Read(project)
	if err != nil || snap == nil {
		t.Fatalf("read: %v %v", snap, err)
	}
	if _, err := os.Stat(filepath.Join(newCoda, "s1.json")); err != nil {
		t.Fatal("s1 not moved")
	}
	if b, _ := os.ReadFile(filepath.Join(newCoda, "s2.json")); string(b) != `{"nome":"nuova"}` {
		t.Fatalf("s2 = %s", b)
	}
	if _, err := os.Stat(filepath.Join(newCoda, "nascoste", "voci.json")); err != nil {
		t.Fatal("hidden items not moved")
	}
	if steps := TurnPlan(project, "s1"); len(steps) != 1 {
		t.Fatalf("turn plan %v", steps)
	}
	if _, err := os.Stat(oldCoda); !os.IsNotExist(err) {
		t.Fatal("old coda folder left")
	}
	if _, err := os.Stat(filepath.Join(project, OldFolder, "altro.txt")); err != nil {
		t.Fatal("CodeCLI's file removed")
	}
	// A session started before still writes there: moved on the next look.
	if err := os.MkdirAll(oldCoda, 0o755); err != nil {
		t.Fatal(err)
	}
	write(filepath.Join(oldCoda, "s3.json"), `{"nome":"tre"}`)
	Signature(project)
	if _, err := os.Stat(filepath.Join(newCoda, "s3.json")); err != nil {
		t.Fatal("late write not moved")
	}
}
