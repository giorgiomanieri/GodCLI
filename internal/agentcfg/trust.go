package agentcfg

import (
	"bufio"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
)

var errUnchanged = errors.New("unchanged")

// carryTrust gives a Claude account the trust another one had for a
// session's folder, so the session resumed there does not stop at "Trust this
// folder?" (a question only the terminal can answer).
func (s *Service) carryTrust(from, to Account, transcript string) {
	cwd := transcriptCwd(transcript)
	if cwd == "" {
		return
	}
	src, err := readObjectFile(s.claudeJSON(from))
	if err != nil {
		return
	}
	key, ok := trustedKey(src.child("projects"), cwd)
	if !ok {
		return
	}
	_ = updateObjectFile(s.claudeJSON(to), func(o *object) error {
		projects := o.child("projects")
		if _, ok := trustedKey(projects, cwd); ok {
			return errUnchanged
		}
		p := projects.child(key)
		if err := p.setValue("hasTrustDialogAccepted", true); err != nil {
			return err
		}
		projects.setChild(key, p)
		o.setChild("projects", projects)
		return nil
	})
}

// trustedKey is the key of projects that trusts cwd: the folder itself or one
// above it, as Claude accepts, drive letters and slashes compared loosely.
func trustedKey(projects *object, cwd string) (string, bool) {
	want := folderKey(cwd)
	for _, k := range projects.keys {
		f := folderKey(k)
		if f != want && !strings.HasPrefix(want, strings.TrimSuffix(f, "/")+"/") {
			continue
		}
		var p struct {
			Trusted bool `json:"hasTrustDialogAccepted"`
		}
		if json.Unmarshal(projects.get(k), &p) == nil && p.Trusted {
			return k, true
		}
	}
	return "", false
}

func folderKey(p string) string {
	return strings.ToLower(filepath.ToSlash(filepath.Clean(filepath.FromSlash(p))))
}

// transcriptCwd is the folder a Claude transcript says its session ran in.
func transcriptCwd(path string) string {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	sc := bufio.NewScanner(io.LimitReader(f, 4<<20))
	sc.Buffer(make([]byte, 64<<10), 4<<20)
	for sc.Scan() {
		var row struct {
			Cwd string `json:"cwd"`
		}
		if json.Unmarshal(sc.Bytes(), &row) == nil && row.Cwd != "" && filepath.IsAbs(row.Cwd) {
			return row.Cwd
		}
	}
	return ""
}

// findTranscript looks for a Claude session's transcript in every account's
// folder, for a resume whose known path is missing (a session just moved,
// the catalog not caught up).
func (s *Service) findTranscript(provider, sessionID string) string {
	if provider != "claude" || sessionID == "" || strings.ContainsAny(sessionID, `/\*?[`) {
		return ""
	}
	for _, a := range s.Profiles(provider) {
		if m, _ := filepath.Glob(filepath.Join(a.Dir, "projects", "*", sessionID+".jsonl")); len(m) > 0 {
			return m[0]
		}
	}
	return ""
}
