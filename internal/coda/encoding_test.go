package coda

import (
	"os"
	"path/filepath"
	"testing"
	"unicode/utf16"
)

// Windows PowerShell, which Codex writes its files with, does not write plain UTF-8.
func TestReadsFilesWrittenByPowerShell(t *testing.T) {
	const doc = `{"nome": "Qualità", "compiti": [], "attesa": ["è pronto"]}`
	little, big := []byte{0xFF, 0xFE}, []byte{0xFE, 0xFF}
	for _, u := range utf16.Encode([]rune(doc)) {
		little = append(little, byte(u), byte(u>>8))
		big = append(big, byte(u>>8), byte(u))
	}
	var codePage []byte
	for _, r := range doc {
		codePage = append(codePage, byte(r))
	}
	for name, data := range map[string][]byte{
		"plain": []byte(doc), "bom": append([]byte{0xEF, 0xBB, 0xBF}, doc...), "utf16le": little, "utf16be": big, "codepage": codePage,
	} {
		project := t.TempDir()
		if err := os.WriteFile(filepath.Join(Ensure(project), "s1.json"), data, 0o644); err != nil {
			t.Fatal(err)
		}
		snap, err := Read(project)
		if err != nil || snap == nil || len(snap.Entries) != 1 {
			t.Fatalf("%s: %v %v", name, snap, err)
		}
		if e := snap.Entries[0]; e.Error != "" || e.Name != "Qualità" || len(e.Waiting) != 1 || e.Waiting[0] != "è pronto" {
			t.Errorf("%s: %+v", name, e)
		}
	}
}
