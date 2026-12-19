package transcript

import (
	"encoding/json"
	"os"
	"strings"
	"time"
)

// maxUsageRows bounds the assistant rows looked at, from the newest back, for the context and the
// cache: the answer is almost always in the last few, and a page read must stay cheap.
const maxUsageRows = 400

const (
	cacheTTL5m = int64(5 * time.Minute / time.Millisecond)
	cacheTTL1h = int64(time.Hour / time.Millisecond)
)

// CacheInfo says when the newest response was made and how long its prompt cache lives (Claude).
type CacheInfo struct {
	// LastRequestAt is the newest response's time in Unix milliseconds.
	LastRequestAt int64 `json:"lastRequestAt"`
	// TTLMs is 300000 (5 minutes) or 3600000 (1 hour).
	TTLMs int64 `json:"ttlMs"`
}

// claudeUsage is what one assistant row says about its response's tokens.
type claudeUsage struct {
	at               int64
	model            string
	in, cr, cc       int64
	write5m, write1h int64
	hasCreationSplit bool
}

// claudeUsageIn reads the time, the model and the usage of an assistant row; ok is false when the
// row has no usage or no real model ("<synthetic>" rows are written by the CLI, not the API).
func claudeUsageIn(line []byte) (u claudeUsage, ok bool) {
	var ts string
	var msg []byte
	eachField(line, func(k, v []byte) bool {
		switch string(k) {
		case "timestamp":
			s, _ := strInner(v)
			ts = string(s)
		case "message":
			msg = v
		}
		return true
	})
	if len(msg) == 0 {
		return u, false
	}
	var usage []byte
	eachField(msg, func(k, v []byte) bool {
		switch string(k) {
		case "model":
			s, _ := strInner(v)
			u.model = string(s)
		case "usage":
			usage = v
		}
		return true
	})
	if validModel(u.model) == "" || len(usage) == 0 || isNull(usage) {
		return u, false
	}
	var raw struct {
		In            float64 `json:"input_tokens"`
		CR            float64 `json:"cache_read_input_tokens"`
		CC            float64 `json:"cache_creation_input_tokens"`
		CacheCreation *struct {
			E5m float64 `json:"ephemeral_5m_input_tokens"`
			E1h float64 `json:"ephemeral_1h_input_tokens"`
		} `json:"cache_creation"`
	}
	if json.Unmarshal(usage, &raw) != nil {
		return u, false
	}
	u.in, u.cr, u.cc = f2i(raw.In), f2i(raw.CR), f2i(raw.CC)
	if raw.CacheCreation != nil {
		u.hasCreationSplit = true
		u.write5m, u.write1h = f2i(raw.CacheCreation.E5m), f2i(raw.CacheCreation.E1h)
	}
	if t, err := time.Parse(time.RFC3339Nano, ts); err == nil {
		u.at = t.UnixMilli()
	}
	return u, true
}

// cacheTTL tells from one response's writes how long the cache lives; decided is false when the
// response wrote no cache (or did not say which kind), so an older write has to decide.
func (u claudeUsage) cacheTTL() (ttl int64, decided bool) {
	switch {
	case u.write1h > 0:
		return cacheTTL1h, true
	case u.write5m > 0:
		return cacheTTL5m, true
	case !u.hasCreationSplit && u.cc > 0:
		return cacheTTL1h, true // a write of unknown kind: the longer one, as the contract's default
	}
	return 0, false
}

// fillContext sets the page's context (and, for Claude, the cache) from the newest responses.
// Callers hold ix.mu and have finalized the index.
func (ix *Index) fillContext(page *Page) {
	f, err := os.Open(ix.path)
	if err != nil {
		return
	}
	defer f.Close()
	if IsMirrored(ix.provider) {
		ix.mirrorContext(f, page)
		return
	}
	if ix.provider == ProviderCodex {
		if ix.tokenRow > 0 {
			if line, err := ix.readLineAt(f, ix.tokenRow-1); err == nil {
				page.TokenUsage = tokenUsageIn(line)
				page.Context = page.TokenUsage
			}
		}
		return
	}
	var newest *claudeUsage
	seen := 0
	for i := len(ix.rows) - 1; i >= 0 && seen < maxUsageRows; i-- {
		r := &ix.rows[i]
		if r.kind != rkConv || r.flags&fAssistant == 0 || r.flags&fSidechain != 0 || ix.isDead(i) {
			continue
		}
		seen++
		line, err := ix.readLineAt(f, i)
		if err != nil {
			continue
		}
		u, ok := claudeUsageIn(line)
		if !ok {
			continue
		}
		if newest == nil {
			newest = &u
			used := u.in + u.cr + u.cc
			total := int64(200000)
			if strings.Contains(strings.ToLower(u.model), "[1m]") || used > 200000 || ix.compactedPast(f, 200000) {
				total = 1000000
			}
			page.Context = &TokenUsage{Used: used, Total: total}
			page.Cache = &CacheInfo{LastRequestAt: u.at, TTLMs: cacheTTL1h}
		}
		if ttl, decided := u.cacheTTL(); decided {
			page.Cache.TTLMs = ttl
			return
		}
	}
}

// compactedPast reports whether a compaction of this session started from more
// than limit tokens: the model then has the larger window, which the transcript
// does not name ("claude-opus-5-5" with or without its 1M context), and a
// session back under 200k after a compaction still has it.
func (ix *Index) compactedPast(f *os.File, limit int64) bool {
	for i := len(ix.rows) - 1; i >= 0; i-- {
		if ix.rows[i].flags&fCompactBoundary == 0 {
			continue
		}
		line, err := ix.readLineAt(f, i)
		if err != nil {
			continue
		}
		var meta struct {
			Snake *struct {
				PreTokens int64 `json:"preTokens"`
				Pre       int64 `json:"pre_tokens"`
			} `json:"compact_metadata"`
			Camel *struct {
				PreTokens int64 `json:"preTokens"`
				Pre       int64 `json:"pre_tokens"`
			} `json:"compactMetadata"`
		}
		if json.Unmarshal(line, &meta) != nil {
			continue
		}
		for _, m := range []*struct {
			PreTokens int64 `json:"preTokens"`
			Pre       int64 `json:"pre_tokens"`
		}{meta.Snake, meta.Camel} {
			if m != nil && max(m.PreTokens, m.Pre) > limit {
				return true
			}
		}
	}
	return false
}
