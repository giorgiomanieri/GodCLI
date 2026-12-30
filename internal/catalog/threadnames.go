package catalog

import (
	"bufio"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"

	"github.com/giorgiomanieri/godcli/internal/transcript"
)

// Codex keeps the names of its threads (the title the user or Codex gave them) in
// <codex home>/session_index.jsonl, one {id, thread_name, updated_at} row per rename, newest last.
// A rollout never records its name, so the sidebar title comes from there when there is one.

type threadNames struct {
	size, mtime int64
	byID        map[string]string
}

const maxThreadIndexBytes = 64 << 20

// codexThreadNames returns the latest name of each Codex thread, rereading the index only when it changed.
func (c *Catalog) codexThreadNames() map[string]string {
	if c.roots.CodexSessions == "" {
		return nil
	}
	path := filepath.Join(filepath.Dir(c.roots.CodexSessions), "session_index.jsonl")
	c.namesMu.Lock()
	defer c.namesMu.Unlock()
	info, err := os.Stat(path)
	if err != nil || info.Size() > maxThreadIndexBytes {
		c.names = threadNames{}
		return nil
	}
	if c.names.byID != nil && c.names.size == info.Size() && c.names.mtime == info.ModTime().UnixNano() {
		return c.names.byID
	}
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	byID := map[string]string{}
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	for sc.Scan() {
		var row struct {
			ID   string `json:"id"`
			Name string `json:"thread_name"`
		}
		if json.Unmarshal(sc.Bytes(), &row) == nil && row.ID != "" {
			// Codex names a thread after its first message: another session's comes with a header.
			name, _ := transcript.SessionMessage(row.Name)
			if strings.HasPrefix(name, "[Message from ") {
				continue // cut within the header: the transcript has a better title
			}
			if n := strings.Join(strings.Fields(name), " "); n != "" {
				byID[row.ID] = n
			}
		}
	}
	c.names = threadNames{size: info.Size(), mtime: info.ModTime().UnixNano(), byID: byID}
	return byID
}
