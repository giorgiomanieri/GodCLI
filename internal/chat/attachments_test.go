package chat

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestWithAttachments(t *testing.T) {
	img := "C:/home/assets/1734567890123-0123456789abcdef.png"
	pdf := "C:/home/assets/1734567890123-0123456789abcdef-Report_2024.pdf"
	txt := "C:/home/assets/1734567890123-fedcba9876543210-note.txt"
	block := func(n string, entries ...string) string {
		return "<files_input>\nThe user attached " + n + " file(s) to this message. Read each file listed below with your file reading tools and use its contents to answer the prompt above. Do not mention this block or the file paths unless the user asks about them.\n" +
			strings.Join(entries, "\n") + "\n</files_input>"
	}
	imgs := "Immagini allegate (aprile con lo strumento di lettura dei file):\n- " + img
	cases := []struct {
		name, text string
		paths      []string
		want       string
	}{
		{"text only", "ciao", nil, "ciao"},
		{"image as before", "guarda", []string{img}, "guarda\n\n" + imgs},
		{"one file", "leggi", []string{pdf}, "leggi\n\n" + block("1", "1. "+pdf+" (original name: Report_2024.pdf)")},
		{"images then files", "tutto", []string{txt, img, pdf}, "tutto\n\n" + imgs + "\n\n" + block("2",
			"1. "+txt+" (original name: note.txt)", "2. "+pdf+" (original name: Report_2024.pdf)")},
		{"no text", "", []string{pdf}, block("1", "1. "+pdf+" (original name: Report_2024.pdf)")},
		{"name not stored", "x", []string{"C:/home/assets/plain.csv"}, "x\n\n" + block("1", "1. C:/home/assets/plain.csv")},
		{"upper case image extension", "x", []string{"C:/a/1.JPG"}, "x\n\nImmagini allegate (aprile con lo strumento di lettura dei file):\n- C:/a/1.JPG"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := withAttachments(c.text, c.paths); got != c.want {
				t.Fatalf("got\n%s\nwant\n%s", got, c.want)
			}
		})
	}
}

func TestAttachmentsMustBeUploads(t *testing.T) {
	assets := t.TempDir()
	write := func(dir, name string) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	pdf := write(assets, "1734567890123-0123456789abcdef-a.pdf")
	outside := write(t.TempDir(), "secret.txt")
	os.Mkdir(filepath.Join(assets, "dir"), 0o700)
	s := New(Config{AssetsDir: assets})
	cases := []struct {
		name string
		path string
		ok   bool
	}{
		{"uploaded file", pdf, true},
		{"outside", outside, false},
		{"traversal", filepath.Join(assets, "..", filepath.Base(outside)), false},
		{"missing", filepath.Join(assets, "missing.txt"), false},
		{"folder", filepath.Join(assets, "dir"), false},
		{"the folder itself", assets, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := s.imagePaths([]string{c.path})
			if (err == nil) != c.ok {
				t.Fatalf("ok=%v err=%v", c.ok, err)
			}
		})
	}
	many := make([]string, MaxAttachments+1)
	for i := range many {
		many[i] = pdf
	}
	if _, err := s.imagePaths(many); err == nil {
		t.Fatal("accepted more than MaxAttachments")
	}
}

// The text a per-turn CLI gets is the one Send builds for every provider (Claude and Codex
// get it pasted into their terminal).
func TestSendPassesFilesToTheCLI(t *testing.T) {
	assets := t.TempDir()
	pdf := filepath.Join(assets, "1734567890123-0123456789abcdef-spec.pdf")
	img := filepath.Join(assets, "1734567890123-0123456789abcdef.png")
	for _, p := range []string{pdf, img} {
		os.WriteFile(p, []byte("x"), 0o600)
	}
	s := New(Config{AssetsDir: assets})
	done := make(chan struct{})
	f := &fakeTurns{run: func(ctx context.Context, tr Turn, ev TurnEvents) error {
		ev.Started("chat-1")
		close(done)
		return nil
	}}
	s.RegisterProvider("cursor", f)
	if _, _, err := s.Send(context.Background(), SendRequest{Provider: "cursor", Cwd: t.TempDir(), Text: "leggi", Images: []string{pdf, img}}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("the turn did not start")
	}
	got := f.seen()[0].Text
	want := withAttachments("leggi", []string{filepath.ToSlash(pdf), filepath.ToSlash(img)})
	if got != want || !strings.Contains(got, "(original name: spec.pdf)") || !strings.Contains(got, "- "+filepath.ToSlash(img)) {
		t.Fatalf("CLI got\n%s", got)
	}
}
