package transcript

import (
	"encoding/json"
	"path/filepath"
	"strings"
)

// Move is the folder a fork goes on in, when it is not the source's: the rows'
// working folder From (and the folders inside it) becomes To. The catalog files
// a session under the folder its rows name, so a fork made from a project's tab
// is listed in that project.
type Move struct{ From, To string }

// moveRows rewrites the cwd of each row (Claude's top-level cwd, Codex's payload.cwd).
func moveRows(rows [][]byte, move []Move) [][]byte {
	if len(move) == 0 || move[0].From == "" || move[0].To == "" || SamePath(move[0].From, move[0].To) {
		return rows
	}
	m := move[0]
	out := make([][]byte, len(rows))
	for i, l := range rows {
		out[i] = moveRow(l, m)
	}
	return out
}

func moveRow(line []byte, m Move) []byte {
	var obj map[string]json.RawMessage
	if json.Unmarshal(line, &obj) != nil {
		return line
	}
	changed := false
	if moveField(obj, m) {
		changed = true
	}
	if raw, ok := obj["payload"]; ok {
		var p map[string]json.RawMessage
		if json.Unmarshal(raw, &p) == nil && moveField(p, m) {
			obj["payload"] = rawJSON(p)
			changed = true
		}
	}
	if !changed {
		return line
	}
	b, err := json.Marshal(obj)
	if err != nil {
		return line
	}
	return b
}

func moveField(obj map[string]json.RawMessage, m Move) bool {
	var cwd string
	if raw, ok := obj["cwd"]; !ok || json.Unmarshal(raw, &cwd) != nil || cwd == "" {
		return false
	}
	rest, ok := under(cwd, m.From)
	if !ok {
		return false
	}
	obj["cwd"] = rawJSON(m.To + rest)
	return true
}

// under is what follows root in path ("" for root itself, "\\sub" for a folder inside it).
func under(path, root string) (string, bool) {
	p, r := filepath.Clean(path), filepath.Clean(root)
	if SamePath(p, r) {
		return "", true
	}
	if len(p) > len(r) && SamePath(p[:len(r)], r) && (p[len(r)] == '\\' || p[len(r)] == '/') {
		return p[len(r):], true
	}
	return "", false
}

// SamePath compares two folders as Windows does (letter case aside).
func SamePath(a, b string) bool {
	return strings.EqualFold(filepath.Clean(a), filepath.Clean(b))
}
