package server

import (
	"os"
	"path/filepath"
	"testing"
)

func TestFindCloudFolders(t *testing.T) {
	home := t.TempDir()
	appdata := t.TempDir()
	drive := t.TempDir()
	onedrive := filepath.Join(home, "OneDrive")
	biz := filepath.Join(home, "OneDrive - Contoso")
	dropbox := filepath.Join(home, "Work", "Dropbox")
	gdrive := filepath.Join(drive, "Il mio Drive")
	for _, d := range []string{onedrive, biz, dropbox, gdrive, filepath.Join(home, "Box"), filepath.Join(appdata, "Dropbox")} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	info := `{"personal":{"path":` + quoteJSON(dropbox) + `}}`
	if err := os.WriteFile(filepath.Join(appdata, "Dropbox", "info.json"), []byte(info), 0o600); err != nil {
		t.Fatal(err)
	}
	env := map[string]string{"OneDrive": onedrive, "OneDriveConsumer": onedrive, "OneDriveCommercial": biz, "APPDATA": appdata}
	got := findCloudFolders(home, func(k string) string { return env[k] }, []folderEntry{{Name: "G:", Path: drive}}, "windows")

	want := map[string]string{onedrive: "onedrive", biz: "onedrive", dropbox: "dropbox", gdrive: "gdrive", filepath.Join(home, "Box"): "box"}
	if len(got) != len(want) {
		t.Fatalf("got %d folders, want %d: %+v", len(got), len(want), got)
	}
	for _, c := range got {
		if want[c.Path] != c.Kind {
			t.Errorf("%s: kind %q, want %q", c.Path, c.Kind, want[c.Path])
		}
	}
}

func TestFindCloudFoldersSkipsMissing(t *testing.T) {
	env := map[string]string{"OneDrive": filepath.Join(t.TempDir(), "gone")}
	if got := findCloudFolders(t.TempDir(), func(k string) string { return env[k] }, nil, "windows"); len(got) != 0 {
		t.Fatalf("want none, got %+v", got)
	}
}

func quoteJSON(s string) string {
	b := []byte{'"'}
	for _, r := range s {
		if r == '\\' || r == '"' {
			b = append(b, '\\')
		}
		b = append(b, string(r)...)
	}
	return string(append(b, '"'))
}
