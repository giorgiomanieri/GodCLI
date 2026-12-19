package usage

import (
	"bufio"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// entry is one response's tokens, as read from a transcript.
type entry struct {
	// key is the same for the copies of one response (a forked or resumed session repeats them).
	key   string
	at    int64 // Unix milliseconds
	model string
	tok   Tokens
}

// rateSnapshot is the newest rate_limits a Codex file holds, with the time of its event.
type rateSnapshot struct {
	at  int64
	raw []byte
}

// parsedFile is what one transcript holds, kept while its size and time do not change.
type parsedFile struct {
	size    int64
	mtime   int64
	entries []entry
	rate    *rateSnapshot
}

// scanWorkers bounds the transcripts read at once.
const scanWorkers = 4

// scan reads the transcripts under roots changed since from (older ones cannot hold newer
// responses). An unchanged file is not read again.
func (s *Service) scan(provider string, roots []string, from time.Time) []*parsedFile {
	type job struct {
		path        string
		size, mtime int64
	}
	var jobs []job
	for _, root := range roots {
		_ = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				if d != nil && d.IsDir() && path != root {
					return fs.SkipDir
				}
				return nil
			}
			if d.IsDir() || !strings.HasSuffix(d.Name(), ".jsonl") {
				return nil
			}
			info, err := d.Info()
			if err != nil || info.ModTime().Before(from) {
				return nil
			}
			jobs = append(jobs, job{path, info.Size(), info.ModTime().UnixNano()})
			return nil
		})
	}
	out := make([]*parsedFile, len(jobs))
	var wg sync.WaitGroup
	next := make(chan int)
	for w := 0; w < scanWorkers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range next {
				j := jobs[i]
				s.filesMu.Lock()
				cached := s.files[j.path]
				s.filesMu.Unlock()
				if cached != nil && cached.size == j.size && cached.mtime == j.mtime {
					out[i] = cached
					continue
				}
				pf := parseFile(provider, j.path)
				if pf == nil {
					continue
				}
				pf.size, pf.mtime = j.size, j.mtime
				s.filesMu.Lock()
				s.files[j.path] = pf
				s.filesMu.Unlock()
				out[i] = pf
			}
		}()
	}
	for i := range jobs {
		next <- i
	}
	close(next)
	wg.Wait()
	kept := out[:0]
	for _, pf := range out {
		if pf != nil {
			kept = append(kept, pf)
		}
	}
	return kept
}

// parseFile reads one transcript; nil when it cannot be opened.
func parseFile(provider, path string) *parsedFile {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	r := bufio.NewReaderSize(f, 64<<10)
	pf := &parsedFile{}
	var cx codexState
	for {
		line, err := r.ReadBytes('\n')
		if len(line) > 0 {
			if provider == ProviderCodex {
				cx.line(line, pf)
			} else if e, ok := claudeEntry(line); ok {
				pf.entries = append(pf.entries, e)
			}
		}
		if err != nil {
			if err != io.EOF {
				return pf
			}
			break
		}
	}
	return pf
}

// startOfWindow is the first instant of the oldest of the last days (today included) in loc.
func startOfWindow(now time.Time, days int, loc *time.Location) time.Time {
	n := now.In(loc)
	return time.Date(n.Year(), n.Month(), n.Day()-(days-1), 0, 0, 0, 0, loc)
}

// aggregate adds the responses of the last days by day and by model; a response repeated in
// several files is counted once.
func aggregate(files []*parsedFile, days int, now time.Time, loc *time.Location) History {
	h := History{Days: days, TimeZone: loc.String(), Daily: make([]Day, days)}
	start := startOfWindow(now, days, loc)
	index := map[string]int{}
	for i := range h.Daily {
		d := start.AddDate(0, 0, i).Format("2006-01-02")
		h.Daily[i].Date = d
		index[d] = i
	}
	seen := map[string]bool{}
	models := map[string]*ModelShare{}
	for _, pf := range files {
		active := false
		for _, e := range pf.entries {
			if seen[e.key] {
				continue
			}
			day, ok := index[time.UnixMilli(e.at).In(loc).Format("2006-01-02")]
			if !ok {
				continue
			}
			seen[e.key] = true
			active = true
			h.Daily[day].add(e.tok)
			h.Totals.add(e.tok)
			h.Messages++
			m := models[e.model]
			if m == nil {
				m = &ModelShare{Model: e.model}
				models[e.model] = m
			}
			m.add(e.tok)
			m.Messages++
		}
		if active {
			h.Sessions++
		}
	}
	h.Models = make([]ModelShare, 0, len(models))
	for _, m := range models {
		h.Models = append(h.Models, *m)
	}
	sort.Slice(h.Models, func(i, j int) bool {
		a, b := h.Models[i].Total(), h.Models[j].Total()
		if a != b {
			return a > b
		}
		return h.Models[i].Model < h.Models[j].Model
	})
	return h
}
