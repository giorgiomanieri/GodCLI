package transcript

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
)

const (
	// readBufferBytes is the size of the buffered reader that streams a file.
	readBufferBytes = 256 << 10
	// fingerprintBytes is how many bytes before the indexed end identify "the same file, grown".
	fingerprintBytes = 512
	// DefaultMaxLineBytes is the longest line the index classifies; a longer one is recorded but
	// never parsed (a base64 screenshot is a few megabytes, nothing legitimate is this large).
	DefaultMaxLineBytes = 64 << 20
)

// Options tune [BuildIndex].
type Options struct {
	// Provider forces the transcript format; empty means detect it from the first line.
	Provider Provider
	// SessionID is the Claude session whose rows are read: rows of another session (copied in by a
	// fork) are skipped. Empty means the file name without its extension, which is the session id
	// Claude Code gives its files.
	SessionID string
	// MaxLineBytes bounds the memory one line may take; zero means [DefaultMaxLineBytes].
	MaxLineBytes int
}

// row is what the index keeps of one line: 32 bytes.
type row struct {
	off   int64
	a, b  uint64 // Claude: uuid and parentUuid (last-prompt: b is the leaf); 0 when absent
	n     uint32 // line length without the newline
	msgs  uint16 // chat messages the line produces
	flags uint8
	kind  uint8
}

// resultRef says that row holds the result of the tool call whose id hashes to h.
type resultRef struct {
	h   uint64
	row int32
}

// Index is the line index of one transcript. It is safe for concurrent use.
type Index struct {
	mu        sync.Mutex
	path      string
	provider  Provider
	sessionID string
	maxLine   int

	rows    []row
	results []resultRef
	sorted  int // results[:sorted] is sorted by (h,row)

	size    int64 // bytes consumed: the end of the last complete line
	finger  []byte
	buf     []byte // reusable line assembly buffer
	finalOK bool
	dead    []uint64 // bitset over rows: abandoned branches
	total   int
	// tokenRow is 1 + the newest Codex token_count row with usage, or 0.
	tokenRow int
}

// BuildIndex scans the file once, with a bounded buffer, and indexes its lines.
func BuildIndex(path string, opt Options) (*Index, error) {
	ix := &Index{path: path, provider: opt.Provider, sessionID: opt.SessionID, maxLine: opt.MaxLineBytes}
	if ix.maxLine <= 0 {
		ix.maxLine = DefaultMaxLineBytes
	}
	if ix.sessionID == "" {
		ix.sessionID = strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
	}
	if err := ix.scan(0); err != nil {
		return nil, err
	}
	return ix, nil
}

// Path returns the indexed file.
func (ix *Index) Path() string { return ix.path }

// Provider returns the transcript format.
func (ix *Index) Provider() Provider { ix.mu.Lock(); defer ix.mu.Unlock(); return ix.provider }

// Lines returns the number of indexed lines.
func (ix *Index) Lines() int { ix.mu.Lock(); defer ix.mu.Unlock(); return len(ix.rows) }

// Size returns the number of bytes indexed (the end of the last complete line).
func (ix *Index) Size() int64 { ix.mu.Lock(); defer ix.mu.Unlock(); return ix.size }

// LineOffset returns the byte offset and length (without the newline) of line i.
func (ix *Index) LineOffset(i int) (off int64, length int) {
	ix.mu.Lock()
	defer ix.mu.Unlock()
	return ix.rows[i].off, int(ix.rows[i].n)
}

// Total returns the number of messages of the whole conversation, from the index alone.
func (ix *Index) Total() int {
	ix.mu.Lock()
	defer ix.mu.Unlock()
	ix.finalize()
	return ix.total
}

// Extend reads what was appended to the file since the last scan. When the file shrank or its
// last indexed bytes changed it was rewritten, and the index is rebuilt from the start; rebuilt
// reports that.
func (ix *Index) Extend() (rebuilt bool, err error) {
	ix.mu.Lock()
	defer ix.mu.Unlock()
	f, err := os.Open(ix.path)
	if err != nil {
		return false, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return false, err
	}
	from := ix.size
	if st.Size() < ix.size || !ix.sameBytes(f, ix.size) {
		ix.reset()
		from, rebuilt = 0, true
	}
	if st.Size() == from && !rebuilt {
		return false, nil
	}
	return rebuilt, ix.scanFile(f, from)
}

func (ix *Index) reset() {
	ix.rows, ix.results, ix.sorted, ix.size, ix.finger = ix.rows[:0], ix.results[:0], 0, 0, ix.finger[:0]
	ix.finalOK = false
	ix.tokenRow = 0
}

// sameBytes compares the fingerprint with the file just before offset.
func (ix *Index) sameBytes(f *os.File, offset int64) bool {
	if offset == 0 {
		return true
	}
	cur := make([]byte, len(ix.finger))
	if _, err := f.ReadAt(cur, offset-int64(len(cur))); err != nil {
		return false
	}
	return bytes.Equal(cur, ix.finger)
}

func (ix *Index) scan(from int64) error {
	f, err := os.Open(ix.path)
	if err != nil {
		return err
	}
	defer f.Close()
	return ix.scanFile(f, from)
}

// scanFile streams complete lines starting at byte from and indexes them.
func (ix *Index) scanFile(f *os.File, from int64) error {
	if _, err := f.Seek(from, io.SeekStart); err != nil {
		return err
	}
	rd := bufio.NewReaderSize(f, readBufferBytes)
	off := from
	ix.finalOK = false
	for {
		line, err := ix.readLine(rd)
		if err != nil {
			if errors.Is(err, io.EOF) {
				break // no more lines; a half-written last line is read again next time
			}
			return err
		}
		ix.addLine(off, line)
		off += int64(line.raw)
		ix.size = off
	}
	return ix.refreshFingerprint(f)
}

func (ix *Index) refreshFingerprint(f *os.File) error {
	n := int64(fingerprintBytes)
	if ix.size < n {
		n = ix.size
	}
	ix.finger = append(ix.finger[:0], make([]byte, n)...)
	if n == 0 {
		return nil
	}
	_, err := f.ReadAt(ix.finger, ix.size-n)
	return err
}

type lineRead struct {
	data    []byte // the line without its newline and \r; valid until the next read; nil when too long
	raw     int    // bytes consumed including the newline
	tooLong bool
}

// readLine reads one complete line. A line that spans several reads is assembled in the reusable
// buffer; one that exceeds the limit is skipped without being kept. io.EOF means the file ends
// without a newline (nothing is consumed).
func (ix *Index) readLine(rd *bufio.Reader) (lineRead, error) {
	var out lineRead
	ix.buf = ix.buf[:0]
	for {
		chunk, err := rd.ReadSlice('\n')
		out.raw += len(chunk)
		switch {
		case err == nil && len(ix.buf) == 0 && !out.tooLong:
			out.data = trimEOL(chunk) // the common case: the line sits whole in the reader's buffer
			return out, nil
		case !out.tooLong && len(ix.buf)+len(chunk) > ix.maxLine:
			out.tooLong = true
			ix.buf = ix.buf[:0]
		case !out.tooLong:
			ix.buf = append(ix.buf, chunk...)
		}
		switch {
		case err == nil:
			if !out.tooLong {
				out.data = trimEOL(ix.buf)
			}
			return out, nil
		case errors.Is(err, bufio.ErrBufferFull):
			continue
		default:
			return out, err
		}
	}
}

func trimEOL(d []byte) []byte {
	if n := len(d); n > 0 && d[n-1] == '\n' {
		d = d[:n-1]
	}
	if n := len(d); n > 0 && d[n-1] == '\r' {
		d = d[:n-1]
	}
	return d
}

// addLine classifies one complete line and appends it to the index.
func (ix *Index) addLine(off int64, l lineRead) {
	r := row{off: off, n: uint32(len(l.data))}
	if l.tooLong {
		r.n = uint32(min(l.raw, 1<<32-1))
	}
	data := bytes.TrimSpace(l.data)
	if !l.tooLong && len(data) > 0 && data[0] == '{' {
		if ix.provider == "" {
			ix.provider = detectProvider(data)
		}
		before := len(ix.results)
		if IsMirrored(ix.provider) {
			ix.classifyMirror(data, &r)
		} else if ix.provider == ProviderCodex {
			ix.classifyCodex(data, &r)
		} else {
			ix.classifyClaude(data, &r)
		}
		if r.kind == rkOther {
			ix.results = ix.results[:before]
		}
	}
	ix.rows = append(ix.rows, r)
}

// detectProvider tells a Codex rollout (first line is session_meta) from a Claude transcript.
func detectProvider(first []byte) Provider {
	if p := mirrorProvider(first); p != "" {
		return p
	}
	typ := ""
	eachField(first, func(k, v []byte) bool {
		if string(k) == "type" {
			s, _ := strInner(v)
			typ = string(s)
			return false
		}
		return true
	})
	switch typ {
	case "session_meta", "event_msg", "response_item", "turn_context":
		return ProviderCodex
	}
	return ProviderClaude
}

// sortResults keeps ix.results sorted so a tool call finds its result rows by binary search.
func (ix *Index) sortResults() {
	if ix.sorted == len(ix.results) {
		return
	}
	sort.Slice(ix.results, func(i, j int) bool {
		a, b := ix.results[i], ix.results[j]
		if a.h != b.h {
			return a.h < b.h
		}
		return a.row < b.row
	})
	ix.sorted = len(ix.results)
}

// resultRows returns the rows holding results for the call id (oldest first).
func (ix *Index) resultRows(h uint64) []int32 {
	ix.sortResults()
	lo := sort.Search(len(ix.results), func(i int) bool { return ix.results[i].h >= h })
	var out []int32
	for i := lo; i < len(ix.results) && ix.results[i].h == h; i++ {
		out = append(out, ix.results[i].row)
	}
	return out
}

func (ix *Index) String() string {
	return fmt.Sprintf("transcript.Index{%s %s lines=%d bytes=%d}", ix.provider, ix.path, len(ix.rows), ix.size)
}
