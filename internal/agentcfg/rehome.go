package agentcfg

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// RehomeTarget names the account a Claude session should move to before it
// goes on, "" to stay: when its last turn hit its account's usage limit and
// the active account is another one, signed in, the conversation follows the
// active account instead of failing again with the spent one.
func (s *Service) RehomeTarget(ctx context.Context, provider, transcript string) string {
	if provider != "claude" || transcript == "" {
		return ""
	}
	from := s.ProfileOf(provider, transcript)
	to := s.Active(ctx, provider)
	if from.Name == to.Name {
		return ""
	}
	s.readLogin(&to)
	if !to.SignedIn || !endsInUsageLimit(transcript) {
		return ""
	}
	return to.Name
}

// endsInUsageLimit says whether a Claude transcript's last message is the
// CLI's "you've hit your limit" answer.
func endsInUsageLimit(path string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	const tail = 256 << 10
	if info, err := f.Stat(); err == nil && info.Size() > tail {
		_, _ = f.Seek(info.Size()-tail, io.SeekStart)
	}
	data, err := io.ReadAll(io.LimitReader(f, tail))
	if err != nil {
		return false
	}
	lines := bytes.Split(data, []byte("\n"))
	for i := len(lines) - 1; i >= 0; i-- {
		line := bytes.TrimSpace(lines[i])
		if len(line) == 0 {
			continue
		}
		var row struct {
			Type        string `json:"type"`
			IsSidechain bool   `json:"isSidechain"`
			APIError    string `json:"apiError"`
			Quota       *struct {
				Status string `json:"status"`
			} `json:"quotaLimits"`
		}
		if json.Unmarshal(line, &row) != nil {
			continue // the first line of the tail may be cut
		}
		if row.IsSidechain || row.Type != "assistant" && row.Type != "user" {
			continue
		}
		return row.Type == "assistant" && (row.APIError == "usage_limit_reached" || row.Quota != nil && row.Quota.Status == "rejected")
	}
	return false
}

// ReturnToOwner moves a Claude transcript back to the folder of the account
// its last session-owner row names, when another account's folder holds it:
// after Claude copied a moved session to the account it ran with, the
// original stays with the account that started it, as Claude says.
func (s *Service) ReturnToOwner(ctx context.Context, provider, transcript string) {
	if provider != "claude" || transcript == "" {
		return
	}
	owner := sessionOwner(transcript)
	holder := s.ProfileOf(provider, transcript)
	rel, err := filepath.Rel(filepath.Join(holder.Dir, "projects"), transcript)
	if err != nil || strings.HasPrefix(rel, "..") {
		return
	}
	for _, a := range s.Profiles(provider) {
		if a.Name == holder.Name {
			continue
		}
		target := filepath.Join(a.Dir, "projects", rel)
		if owner == "" && fileExists(target) {
			// Only rows Claude wrote after the move: they join the original.
			mergeStub(transcript, target)
			return
		}
		if owner == "" || s.accountUUID(a) != owner {
			continue
		}
		if fileExists(target) {
			// Moved already: what Claude wrote after (its last rows) joins it.
			mergeStub(transcript, target)
			return
		}
		_, _ = s.MoveSession(ctx, provider, transcript, a.Name)
		return
	}
}

func fileExists(p string) bool { _, err := os.Stat(p); return err == nil }

// mergeStub appends to a transcript the rows Claude wrote at its old place
// after it moved, and removes that file, when it holds no conversation.
func mergeStub(stub, target string) {
	data, err := os.ReadFile(stub)
	if err != nil || len(data) > 1<<20 || bytes.Contains(data, []byte(`"type":"user"`)) || bytes.Contains(data, []byte(`"type":"assistant"`)) {
		return
	}
	f, err := os.OpenFile(target, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		return
	}
	if len(data) > 0 && data[len(data)-1] != '\n' {
		data = append(data, '\n')
	}
	_, werr := f.Write(data)
	if f.Close() == nil && werr == nil {
		_ = os.Remove(stub)
	}
}

// accountUUID is the Claude account a profile is signed in with ("" when none).
func (s *Service) accountUUID(a Account) string {
	data, err := readFile(s.claudeJSON(a))
	if err != nil || data == nil {
		return ""
	}
	var cfg struct {
		OAuthAccount *struct {
			UUID string `json:"accountUuid"`
		} `json:"oauthAccount"`
	}
	if json.Unmarshal(data, &cfg) != nil || cfg.OAuthAccount == nil {
		return ""
	}
	return cfg.OAuthAccount.UUID
}

// sessionOwner is the account the last session-owner row of a transcript names.
func sessionOwner(path string) string {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	const tail = 1 << 20
	if info, err := f.Stat(); err == nil && info.Size() > tail {
		_, _ = f.Seek(info.Size()-tail, io.SeekStart)
	}
	data, _ := io.ReadAll(io.LimitReader(f, tail))
	lines := bytes.Split(data, []byte("\n"))
	for i := len(lines) - 1; i >= 0; i-- {
		if !bytes.Contains(lines[i], []byte(`"session-owner"`)) {
			continue
		}
		var row struct {
			Type string `json:"type"`
			UUID string `json:"accountUuid"`
		}
		if json.Unmarshal(bytes.TrimSpace(lines[i]), &row) == nil && row.Type == "session-owner" {
			return row.UUID
		}
	}
	return ""
}
