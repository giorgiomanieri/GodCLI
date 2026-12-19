package usage

import (
	"bytes"
	"encoding/json"
	"strconv"
	"time"
)

// codexCounts is a token_count's usage: input includes the cached input, output the reasoning.
type codexCounts struct {
	In     int64 `json:"input_tokens"`
	Cached int64 `json:"cached_input_tokens"`
	Out    int64 `json:"output_tokens"`
	Total  int64 `json:"total_tokens"`
}

func (c codexCounts) tokens() Tokens {
	return Tokens{Input: max(0, c.In-c.Cached), Output: c.Out, CacheRead: c.Cached}
}

// codexState follows one Codex session file: its model (from turn_context) and its running total.
type codexState struct {
	model string
	prev  codexCounts
}

// line reads one row of a Codex session file into pf: a response's tokens from each token_count
// (the growth of total_token_usage; last_token_usage when the total went back) and the newest
// rate_limits.
func (st *codexState) line(line []byte, pf *parsedFile) {
	isCount := bytes.Contains(line, []byte(`"token_count"`))
	if !isCount && !bytes.Contains(line, []byte(`"turn_context"`)) {
		return
	}
	var row struct {
		Timestamp string `json:"timestamp"`
		Type      string `json:"type"`
		Payload   struct {
			Type  string `json:"type"`
			Model string `json:"model"`
			Info  *struct {
				Total codexCounts `json:"total_token_usage"`
				Last  codexCounts `json:"last_token_usage"`
			} `json:"info"`
			RateLimits json.RawMessage `json:"rate_limits"`
		} `json:"payload"`
	}
	if json.Unmarshal(line, &row) != nil {
		return
	}
	if row.Type == "turn_context" {
		if row.Payload.Model != "" {
			st.model = row.Payload.Model
		}
		return
	}
	if row.Type != "event_msg" || row.Payload.Type != "token_count" {
		return
	}
	t, err := time.Parse(time.RFC3339Nano, row.Timestamp)
	if err != nil {
		return
	}
	at := t.UnixMilli()
	if rl := row.Payload.RateLimits; len(rl) > 0 && !bytes.Equal(rl, []byte("null")) {
		if pf.rate == nil || at >= pf.rate.at {
			pf.rate = &rateSnapshot{at: at, raw: append([]byte(nil), rl...)}
		}
	}
	info := row.Payload.Info
	if info == nil {
		return
	}
	cur := info.Total
	var delta codexCounts
	switch {
	case cur.Total > st.prev.Total:
		delta = codexCounts{In: cur.In - st.prev.In, Cached: cur.Cached - st.prev.Cached, Out: cur.Out - st.prev.Out, Total: cur.Total - st.prev.Total}
	case cur.Total == st.prev.Total:
		return // the same total written again: no new response
	default:
		delta = info.Last // the total started over
	}
	st.prev = cur
	model := st.model
	if model == "" {
		model = "codex"
	}
	// Copied events (a fork) keep their time and total, so they share the key.
	key := "x:" + row.Timestamp + ":" + strconv.FormatInt(cur.Total, 10)
	pf.entries = append(pf.entries, entry{key: key, at: at, model: model, tok: delta.tokens()})
}

// codexWindow is one window of a rate_limits snapshot, in the shapes Codex has written.
type codexWindow struct {
	UsedPercent     *float64        `json:"used_percent"`
	WindowMinutes   *int64          `json:"window_minutes"`
	ResetsAt        json.RawMessage `json:"resets_at"`
	ResetsInSeconds *float64        `json:"resets_in_seconds"`
}

// codexLimits builds the plan limits from the newest rate_limits of the files.
func codexLimits(files []*parsedFile, signedIn bool, now time.Time) Limits {
	var newest *rateSnapshot
	for _, pf := range files {
		if pf.rate != nil && (newest == nil || pf.rate.at > newest.at) {
			newest = pf.rate
		}
	}
	if newest == nil {
		if !signedIn {
			return Limits{Status: StatusSignedOut, Windows: []Window{}}
		}
		return Limits{Status: StatusNoData, Windows: []Window{}}
	}
	l, ok := parseCodexRateLimits(newest.raw, time.UnixMilli(newest.at), now)
	if !ok {
		return Limits{Status: StatusNoData, Windows: []Window{}}
	}
	return l
}

// parseCodexRateLimits reads a rate_limits object observed at "at". A window whose reset is past
// has started again since: it shows 0% and Passed.
func parseCodexRateLimits(raw []byte, at, now time.Time) (Limits, bool) {
	var rl struct {
		Primary   *codexWindow `json:"primary"`
		Secondary *codexWindow `json:"secondary"`
		PlanType  string       `json:"plan_type"`
	}
	if json.Unmarshal(raw, &rl) != nil {
		return Limits{}, false
	}
	l := Limits{Status: StatusOK, Plan: rl.PlanType, Windows: []Window{}, ObservedAt: at.UTC().Format(time.RFC3339)}
	for _, x := range []struct {
		id string
		w  *codexWindow
	}{{"primary", rl.Primary}, {"secondary", rl.Secondary}} {
		if x.w == nil || x.w.UsedPercent == nil {
			continue
		}
		w := Window{ID: x.id, Kind: "other", UsedPercent: clampPercent(*x.w.UsedPercent)}
		if x.w.WindowMinutes != nil {
			w.WindowMinutes = *x.w.WindowMinutes
			switch m := w.WindowMinutes; {
			case m >= 240 && m <= 360:
				w.Kind = "session"
			case m >= 6*24*60 && m <= 8*24*60:
				w.Kind = "weekly"
			}
		}
		var reset time.Time
		if t, ok := resetTime(x.w.ResetsAt); ok {
			reset = t
		} else if x.w.ResetsInSeconds != nil {
			reset = at.Add(time.Duration(*x.w.ResetsInSeconds * float64(time.Second)))
		}
		if !reset.IsZero() {
			w.ResetsAt = reset.UTC().Format(time.RFC3339)
			if !reset.After(now) {
				w.UsedPercent, w.Passed = 0, true
			}
		}
		l.Windows = append(l.Windows, w)
	}
	if len(l.Windows) == 0 {
		return Limits{}, false
	}
	sortWindows(l.Windows)
	return l, true
}

// resetTime reads resets_at: Unix seconds, or an RFC 3339 string.
func resetTime(raw json.RawMessage) (time.Time, bool) {
	if len(raw) == 0 || bytes.Equal(raw, []byte("null")) {
		return time.Time{}, false
	}
	var secs float64
	if json.Unmarshal(raw, &secs) == nil && secs > 0 {
		return time.Unix(int64(secs), 0), true
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		if t, err := time.Parse(time.RFC3339Nano, s); err == nil {
			return t, true
		}
	}
	return time.Time{}, false
}
