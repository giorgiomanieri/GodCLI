package transcript

import (
	"os"
	"path/filepath"
	"testing"
)

// TestCrossSessionMessageHidden: what another session sends is not shown as the person's prompt.
func TestCrossSessionMessageHidden(t *testing.T) {
	sid := "22222222-2222-2222-2222-222222222222"
	rows := `{"type":"user","uuid":"a","sessionId":"` + sid + `","timestamp":"t1","message":{"role":"user","content":"ciao"}}
{"type":"user","uuid":"b","parentUuid":"a","sessionId":"` + sid + `","timestamp":"t2","message":{"role":"user","content":"<cross-session-message from=\"uds:x\" from-name=\"Vista\">Vista pronta</cross-session-message>"}}
{"type":"user","uuid":"c","parentUuid":"b","sessionId":"` + sid + `","timestamp":"t3","message":{"role":"user","content":[{"type":"text","text":"<cross-session-message from=\"uds:x\">altro</cross-session-message>"}]}}
`
	path := filepath.Join(t.TempDir(), sid+".jsonl")
	os.WriteFile(path, []byte(rows), 0o644)
	ix := mustIndex(t, path)
	p := mustPage(t, ix, 50, 0)
	if ix.Total() != 1 || len(p.Messages) != 1 || p.Messages[0].Content != "ciao" {
		t.Fatalf("total %d, %+v", ix.Total(), p.Messages)
	}
}
