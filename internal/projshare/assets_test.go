package projshare

import (
	"os"
	"path/filepath"
	"testing"
)

func TestShareAsset(t *testing.T) {
	a, b := t.TempDir(), t.TempDir()
	proj := t.TempDir()
	name := "1797851389395-392a7f9bc883a9dc.png"
	if err := os.WriteFile(filepath.Join(a, name), []byte("png"), 0o600); err != nil {
		t.Fatal(err)
	}
	sa, sb := &Service{AssetsDir: a}, &Service{AssetsDir: b}
	if err := sa.ShareAsset(proj, "../x"); err != ErrBadAsset {
		t.Fatalf("bad name: %v", err)
	}
	if err := sa.ShareAsset(proj, name); err != nil {
		t.Fatal(err)
	}
	sb.receiveAssets(proj)
	if got, _ := os.ReadFile(filepath.Join(b, name)); string(got) != "png" {
		t.Fatal("attachment not received")
	}
	data := replacePath([]byte(`{"text":"see `+jsonInner(filepath.Join(a, name))+`"}`), a, b)
	if want := `{"text":"see ` + jsonInner(filepath.Join(b, name)) + `"}`; string(data) != want {
		t.Fatalf("path %s", data)
	}
}
