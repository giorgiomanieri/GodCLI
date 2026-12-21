package agentcfg

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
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
