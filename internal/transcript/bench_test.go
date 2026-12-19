package transcript

import (
	"bufio"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

const benchFileBytes = 50 << 20

var (
	benchOnce sync.Once
	benchDir  string
	benchPath string
	benchErr  error
)

func TestMain(m *testing.M) {
	code := m.Run()
	if benchDir != "" {
		os.RemoveAll(benchDir)
	}
	os.Exit(code)
}

// benchFile writes (once) a 50 MB Claude transcript shaped like a real one: prompts, streamed
// assistant rows of one response, tool calls with sizeable results, progress rows and an edit fork.
func benchFile(b *testing.B) string {
	benchOnce.Do(func() {
		benchDir, benchErr = os.MkdirTemp("", "godcli-transcript-bench-")
		if benchErr != nil {
			return
		}
		sid := "55555555-5555-5555-5555-555555555555"
		benchPath = filepath.Join(benchDir, sid+".jsonl")
		f, err := os.Create(benchPath)
		if err != nil {
			benchErr = err
			return
		}
		defer f.Close()
		w := bufio.NewWriterSize(f, 1<<20)
		defer w.Flush()
		blob := strings.Repeat("package main // some tool output line\\n", 220) // ~8 KB result
		written, n, parent := 0, 0, "root"
		emit := func(s string) {
			w.WriteString(s)
			w.WriteByte('\n')
			written += len(s) + 1
		}
		for written < benchFileBytes {
			n++
			u, a1, a2, tr, p, a3 := fmt.Sprint("u", n), fmt.Sprint("a", n, "x"), fmt.Sprint("a", n, "y"), fmt.Sprint("t", n), fmt.Sprint("p", n), fmt.Sprint("a", n, "z")
			emit(fmt.Sprintf(`{"parentUuid":%q,"isSidechain":false,"userType":"external","cwd":"D:\\proj","sessionId":%q,"version":"2.1.300","type":"user","message":{"role":"user","content":"Please look at module %d and explain what it does, then fix the bug"},"uuid":%q,"timestamp":"2026-12-19T10:00:00.000Z"}`, parent, sid, n, u))
			emit(fmt.Sprintf(`{"parentUuid":%q,"isSidechain":false,"sessionId":%q,"type":"assistant","message":{"id":"msg_%d","role":"assistant","model":"claude-opus-5","content":[{"type":"text","text":"Let me look at the code first, then I will explain it."}],"usage":{"input_tokens":10,"output_tokens":20,"cache_read_input_tokens":3000,"cache_creation_input_tokens":0}},"uuid":%q,"timestamp":"2026-12-19T10:00:01.000Z"}`, u, sid, n, a1))
			emit(fmt.Sprintf(`{"parentUuid":%q,"isSidechain":false,"sessionId":%q,"type":"assistant","message":{"id":"msg_%d","role":"assistant","model":"claude-opus-5","content":[{"type":"tool_use","id":"toolu_%d","name":"Read","input":{"file_path":"src/mod%d.go"}}],"usage":{"input_tokens":10,"output_tokens":60,"cache_read_input_tokens":3000,"cache_creation_input_tokens":0}},"uuid":%q,"timestamp":"2026-12-19T10:00:02.000Z"}`, a1, sid, n, n, n, a2))
			emit(fmt.Sprintf(`{"parentUuid":%q,"isSidechain":false,"sessionId":%q,"type":"progress","data":{"type":"hook_progress","hookEvent":"PostToolUse"},"uuid":%q,"timestamp":"2026-12-19T10:00:02.500Z"}`, a2, sid, p))
			emit(fmt.Sprintf(`{"parentUuid":%q,"isSidechain":false,"sessionId":%q,"type":"user","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_%d","content":%q}]},"uuid":%q,"timestamp":"2026-12-19T10:00:03.000Z","toolUseResult":{"type":"text","file":{"filePath":"src/mod%d.go","content":%q}}}`, p, sid, n, blob, tr, n, blob))
			emit(fmt.Sprintf(`{"parentUuid":%q,"isSidechain":false,"sessionId":%q,"type":"assistant","message":{"id":"msg_%d_b","role":"assistant","model":"claude-opus-5","content":[{"type":"text","text":"The module reads its input and returns early on an error."}],"usage":{"input_tokens":10,"output_tokens":90,"cache_read_input_tokens":4000,"cache_creation_input_tokens":0}},"uuid":%q,"timestamp":"2026-12-19T10:00:04.000Z"}`, tr, sid, n, a3))
			parent = a3
		}
	})
	if benchErr != nil {
		b.Fatal(benchErr)
	}
	return benchPath
}

// BenchmarkBuildIndex50MB indexes a 50 MB transcript: time, throughput and allocations.
func BenchmarkBuildIndex50MB(b *testing.B) {
	path := benchFile(b)
	st, _ := os.Stat(path)
	b.SetBytes(st.Size())
	b.ReportAllocs()
	var ix *Index
	for i := 0; i < b.N; i++ {
		var err error
		if ix, err = BuildIndex(path, Options{}); err != nil {
			b.Fatal(err)
		}
	}
	b.ReportMetric(float64(ix.Lines()), "lines")
	b.ReportMetric(float64(len(ix.rows))*32/1024, "index-KiB")
}

// BenchmarkReadPage50MB reads the newest page of 50 messages from an indexed 50 MB transcript.
func BenchmarkReadPage50MB(b *testing.B) {
	ix, err := BuildIndex(benchFile(b), Options{})
	if err != nil {
		b.Fatal(err)
	}
	ix.Total()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		p, err := ix.ReadPage(50, 0)
		if err != nil || len(p.Messages) != 50 {
			b.Fatalf("page: %d messages, err %v", len(p.Messages), err)
		}
	}
}

// BenchmarkExtend measures the cost of noticing that nothing was appended.
func BenchmarkExtend(b *testing.B) {
	ix, err := BuildIndex(benchFile(b), Options{})
	if err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := ix.Extend(); err != nil {
			b.Fatal(err)
		}
	}
}
