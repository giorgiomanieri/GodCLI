package agentcfg

import (
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
)

// A small TOML reader and line editor for Codex's config.toml. It reads the
// whole syntax Codex writes (tables, dotted keys, strings, arrays, inline
// tables, numbers, booleans) and changes the file line by line, so comments
// and every key GodCLI does not touch stay as they are.

type tomlDoc struct {
	lines  []string
	tables []*tomlTable // tables[0] is the root (header -1)
}

type tomlTable struct {
	path   []string
	array  bool
	header int // line of the header, -1 for the root
	end    int // first line after the table
	kvs    []tomlKV
}

type tomlKV struct {
	key        []string
	value      any
	start, end int // lines [start, end)
}

var errTomlEOF = errors.New("unexpected end")

func parseTOML(text string) (*tomlDoc, error) {
	text = strings.TrimPrefix(text, "\xef\xbb\xbf")
	text = strings.ReplaceAll(text, "\r\n", "\n")
	d := &tomlDoc{lines: strings.Split(text, "\n")}
	if len(d.lines) > 0 && d.lines[len(d.lines)-1] == "" {
		d.lines = d.lines[:len(d.lines)-1]
	}
	cur := &tomlTable{header: -1}
	d.tables = append(d.tables, cur)
	for i := 0; i < len(d.lines); i++ {
		line := strings.TrimSpace(d.lines[i])
		if line == "" || line[0] == '#' {
			continue
		}
		if line[0] == '[' {
			p := &tparser{s: line}
			path, array, err := p.header()
			if err != nil {
				return nil, fmt.Errorf("line %d: %v", i+1, err)
			}
			cur.end = i
			cur = &tomlTable{path: path, array: array, header: i}
			d.tables = append(d.tables, cur)
			continue
		}
		// key = value, the value maybe running over the next lines.
		start := i
		buf := d.lines[i]
		for {
			p := &tparser{s: buf}
			p.ws()
			key, err := p.key()
			if err == nil {
				p.ws()
				if !p.eat('=') {
					err = errors.New("expected =")
				}
			}
			var v any
			if err == nil {
				p.ws()
				v, err = p.value()
			}
			if err == nil {
				p.ws()
				if !p.done() && p.peek() != '#' {
					err = errors.New("unexpected text after value")
				}
			}
			if errors.Is(err, errTomlEOF) && i+1 < len(d.lines) {
				i++
				buf += "\n" + d.lines[i]
				continue
			}
			if err != nil {
				return nil, fmt.Errorf("line %d: %v", start+1, err)
			}
			cur.kvs = append(cur.kvs, tomlKV{key: key, value: v, start: start, end: i + 1})
			break
		}
	}
	cur.end = len(d.lines)
	return d, nil
}

// tree is the document as nested maps (array tables are left out).
func (d *tomlDoc) tree() map[string]any {
	root := map[string]any{}
	for _, t := range d.tables {
		if t.array {
			continue
		}
		m := descend(root, t.path)
		if m == nil {
			continue
		}
		for _, kv := range t.kvs {
			parent := descend(m, kv.key[:len(kv.key)-1])
			if parent != nil {
				parent[kv.key[len(kv.key)-1]] = kv.value
			}
		}
	}
	return root
}

func descend(m map[string]any, path []string) map[string]any {
	for _, p := range path {
		next, ok := m[p].(map[string]any)
		if !ok {
			if _, taken := m[p]; taken {
				return nil
			}
			next = map[string]any{}
			m[p] = next
		}
		m = next
	}
	return m
}

func (d *tomlDoc) String() string {
	if len(d.lines) == 0 {
		return ""
	}
	return strings.Join(d.lines, "\n") + "\n"
}

func samePath(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func hasPrefix(path, prefix []string) bool {
	return len(path) >= len(prefix) && samePath(path[:len(prefix)], prefix)
}

func (d *tomlDoc) table(path []string) *tomlTable {
	for _, t := range d.tables {
		if !t.array && samePath(t.path, path) {
			return t
		}
	}
	return nil
}

func (d *tomlDoc) splice(from, to int, repl []string) {
	out := append([]string{}, d.lines[:from]...)
	out = append(out, repl...)
	d.lines = append(out, d.lines[to:]...)
}

// reparse rebuilds the tables after an edit; the edits keep the text valid.
func (d *tomlDoc) reparse() {
	nd, err := parseTOML(d.String())
	if err == nil {
		*d = *nd
	}
}

// setKey sets key = encoded in the table at path (which must exist; nil is the root).
// In a table, dotted keys under key ("key.x = 1") are replaced too; at the
// root, where they would be tables of their own, key must not be one.
func (d *tomlDoc) setKey(path []string, key, encoded string) error {
	t := d.table(path)
	if t == nil {
		return errors.New("table not found")
	}
	if len(path) == 0 {
		for _, kv := range t.kvs {
			if len(kv.key) > 1 && kv.key[0] == key {
				return fmt.Errorf("%s is a table, not a value", key)
			}
		}
		for _, x := range d.tables {
			if x.header >= 0 && len(x.path) > 0 && x.path[0] == key {
				return fmt.Errorf("%s is a table, not a value", key)
			}
		}
	} else {
		d.removeDotted(path, key)
		t = d.table(path)
	}
	line := tomlKey(key) + " = " + encoded
	for _, kv := range t.kvs {
		if len(kv.key) == 1 && kv.key[0] == key {
			d.splice(kv.start, kv.end, []string{line})
			d.reparse()
			return nil
		}
	}
	at := t.header + 1
	if n := len(t.kvs); n > 0 {
		at = t.kvs[n-1].end
	} else if t.header < 0 {
		at = 0
	}
	ins := []string{line}
	if t.header < 0 && len(t.kvs) == 0 && at < len(d.lines) && strings.HasPrefix(strings.TrimSpace(d.lines[at]), "[") {
		ins = append(ins, "")
	}
	d.splice(at, at, ins)
	d.reparse()
	return nil
}

// removeKey deletes key from the table at path, with every dotted key under
// it ("key.x = 1"); at the root only the plain key. False when it was not there.
func (d *tomlDoc) removeKey(path []string, key string) bool {
	return d.removeWhere(path, func(k []string) bool { return k[0] == key && (len(path) > 0 || len(k) == 1) })
}

// removeDotted deletes the dotted keys under key ("key.x = 1") in the table at path.
func (d *tomlDoc) removeDotted(path []string, key string) {
	d.removeWhere(path, func(k []string) bool { return len(k) > 1 && k[0] == key })
}

func (d *tomlDoc) removeWhere(path []string, match func([]string) bool) bool {
	removed := false
	for range len(d.lines) + 1 {
		t := d.table(path)
		if t == nil {
			return removed
		}
		hit := -1
		for i, kv := range t.kvs {
			if match(kv.key) {
				hit = i
				break
			}
		}
		if hit < 0 {
			return removed
		}
		d.splice(t.kvs[hit].start, t.kvs[hit].end, nil)
		d.reparse()
		removed = true
	}
	return removed
}

// removeTables deletes the tables at prefix and below it; false when there were none.
func (d *tomlDoc) removeTables(prefix []string) bool {
	removed := false
	for {
		var t *tomlTable
		for _, x := range d.tables {
			if x.header >= 0 && hasPrefix(x.path, prefix) {
				t = x
				break
			}
		}
		if t == nil {
			return removed
		}
		d.splice(t.header, t.end, nil)
		d.reparse()
		removed = true
	}
}

// appendTable adds [path] with the given "key = value" lines at the end.
func (d *tomlDoc) appendTable(path []string, lines []string) {
	for len(d.lines) > 0 && strings.TrimSpace(d.lines[len(d.lines)-1]) == "" {
		d.lines = d.lines[:len(d.lines)-1]
	}
	if len(d.lines) > 0 {
		d.lines = append(d.lines, "")
	}
	parts := make([]string, len(path))
	for i, p := range path {
		parts[i] = tomlKey(p)
	}
	d.lines = append(d.lines, "["+strings.Join(parts, ".")+"]")
	d.lines = append(d.lines, lines...)
	d.reparse()
}

// Encoding.

func bareKey(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if !(r == '-' || r == '_' || r >= '0' && r <= '9' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z') {
			return false
		}
	}
	return true
}

func tomlKey(s string) string {
	if bareKey(s) {
		return s
	}
	return tomlString(s)
}

const backslash = "\\"

func tomlString(s string) string {
	var b strings.Builder
	b.WriteByte('"')
	for _, r := range s {
		switch r {
		case '"':
			b.WriteString(backslash + "\"")
		case '\\':
			b.WriteString(backslash + backslash)
		case '\n':
			b.WriteString(backslash + "n")
		case '\t':
			b.WriteString(backslash + "t")
		case '\r':
			b.WriteString(backslash + "r")
		default:
			if r < 0x20 || r == 0x7f {
				b.WriteString(backslash + "u" + fmt.Sprintf("%04X", r))
			} else {
				b.WriteRune(r)
			}
		}
	}
	b.WriteByte('"')
	return b.String()
}

func tomlStrings(list []string) string {
	parts := make([]string, len(list))
	for i, s := range list {
		parts[i] = tomlString(s)
	}
	return "[" + strings.Join(parts, ", ") + "]"
}

func tomlInline(m map[string]string) string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, len(keys))
	for i, k := range keys {
		parts[i] = tomlKey(k) + " = " + tomlString(m[k])
	}
	if len(parts) == 0 {
		return "{}"
	}
	return "{ " + strings.Join(parts, ", ") + " }"
}

// Parsing.

type tparser struct {
	s string
	i int
}

func (p *tparser) done() bool { return p.i >= len(p.s) }
func (p *tparser) peek() byte {
	if p.done() {
		return 0
	}
	return p.s[p.i]
}
func (p *tparser) eat(c byte) bool {
	if !p.done() && p.s[p.i] == c {
		p.i++
		return true
	}
	return false
}
func (p *tparser) ws() {
	for !p.done() && (p.s[p.i] == ' ' || p.s[p.i] == '\t') {
		p.i++
	}
}

// wsnl skips blanks, new lines and comments (inside arrays).
func (p *tparser) wsnl() {
	for !p.done() {
		switch c := p.s[p.i]; {
		case c == ' ' || c == '\t' || c == '\n' || c == '\r':
			p.i++
		case c == '#':
			for !p.done() && p.s[p.i] != '\n' {
				p.i++
			}
		default:
			return
		}
	}
}

func (p *tparser) header() ([]string, bool, error) {
	p.eat('[')
	array := p.eat('[')
	p.ws()
	key, err := p.key()
	if err != nil {
		return nil, false, err
	}
	p.ws()
	if !p.eat(']') || array && !p.eat(']') {
		return nil, false, errors.New("bad table header")
	}
	p.ws()
	if !p.done() && p.peek() != '#' {
		return nil, false, errors.New("unexpected text after header")
	}
	return key, array, nil
}

func isBareByte(c byte) bool {
	return c == '-' || c == '_' || c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
}

func (p *tparser) key() ([]string, error) {
	var out []string
	for {
		p.ws()
		var part string
		switch c := p.peek(); {
		case c == '"':
			s, err := p.basic()
			if err != nil {
				return nil, err
			}
			part = s
		case c == '\'':
			s, err := p.literal()
			if err != nil {
				return nil, err
			}
			part = s
		default:
			start := p.i
			for !p.done() && isBareByte(p.s[p.i]) {
				p.i++
			}
			if p.i == start {
				return nil, errors.New("expected a key")
			}
			part = p.s[start:p.i]
		}
		out = append(out, part)
		p.ws()
		if !p.eat('.') {
			return out, nil
		}
	}
}

func (p *tparser) value() (any, error) {
	if p.done() {
		return nil, errTomlEOF
	}
	switch c := p.peek(); {
	case c == '"':
		if strings.HasPrefix(p.s[p.i:], "\"\"\"") {
			return p.multi("\"\"\"", true)
		}
		return p.basic()
	case c == '\'':
		if strings.HasPrefix(p.s[p.i:], "'''") {
			return p.multi("'''", false)
		}
		return p.literal()
	case c == '[':
		p.i++
		arr := []any{}
		for {
			p.wsnl()
			if p.done() {
				return nil, errTomlEOF
			}
			if p.eat(']') {
				return arr, nil
			}
			v, err := p.value()
			if err != nil {
				return nil, err
			}
			arr = append(arr, v)
			p.wsnl()
			if p.done() {
				return nil, errTomlEOF
			}
			if p.eat(',') {
				continue
			}
			if p.eat(']') {
				return arr, nil
			}
			return nil, errors.New("expected , or ]")
		}
	case c == '{':
		p.i++
		m := map[string]any{}
		p.ws()
		if p.eat('}') {
			return m, nil
		}
		for {
			p.ws()
			if p.done() {
				return nil, errTomlEOF
			}
			key, err := p.key()
			if err != nil {
				return nil, err
			}
			p.ws()
			if !p.eat('=') {
				return nil, errors.New("expected =")
			}
			p.ws()
			v, err := p.value()
			if err != nil {
				return nil, err
			}
			if parent := descend(m, key[:len(key)-1]); parent != nil {
				parent[key[len(key)-1]] = v
			}
			p.ws()
			if p.done() {
				return nil, errTomlEOF
			}
			if p.eat(',') {
				continue
			}
			if p.eat('}') {
				return m, nil
			}
			return nil, errors.New("expected , or }")
		}
	default:
		start := p.i
		for !p.done() && !strings.ContainsRune(" \t,]}#\n", rune(p.s[p.i])) {
			p.i++
		}
		tok := p.s[start:p.i]
		switch tok {
		case "true":
			return true, nil
		case "false":
			return false, nil
		case "":
			return nil, errors.New("expected a value")
		}
		if n, err := strconv.ParseInt(strings.ReplaceAll(tok, "_", ""), 10, 64); err == nil {
			return n, nil
		}
		return tok, nil // floats, dates: kept as text
	}
}

func (p *tparser) basic() (string, error) {
	p.i++ // opening quote
	var b strings.Builder
	for {
		if p.done() || p.s[p.i] == '\n' {
			return "", errors.New("unterminated string")
		}
		c := p.s[p.i]
		p.i++
		switch c {
		case '"':
			return b.String(), nil
		case '\\':
			if err := p.escape(&b); err != nil {
				return "", err
			}
		default:
			b.WriteByte(c)
		}
	}
}

func (p *tparser) escape(b *strings.Builder) error {
	if p.done() {
		return errTomlEOF
	}
	c := p.s[p.i]
	p.i++
	switch c {
	case 'n':
		b.WriteByte('\n')
	case 't':
		b.WriteByte('\t')
	case 'r':
		b.WriteByte('\r')
	case 'b':
		b.WriteByte(8)
	case 'f':
		b.WriteByte(12)
	case 'e':
		b.WriteByte(0x1b)
	case '"', '\\':
		b.WriteByte(c)
	case 'u', 'U':
		n := 4
		if c == 'U' {
			n = 8
		}
		if p.i+n > len(p.s) {
			return errors.New("bad escape")
		}
		r, err := strconv.ParseUint(p.s[p.i:p.i+n], 16, 32)
		if err != nil {
			return errors.New("bad escape")
		}
		p.i += n
		b.WriteRune(rune(r))
	default:
		return errors.New("bad escape")
	}
	return nil
}

func (p *tparser) literal() (string, error) {
	p.i++
	end := strings.IndexAny(p.s[p.i:], "'\n")
	if end < 0 || p.s[p.i+end] != '\'' {
		return "", errors.New("unterminated string")
	}
	s := p.s[p.i : p.i+end]
	p.i += end + 1
	return s, nil
}

func (p *tparser) multi(delim string, escapes bool) (string, error) {
	p.i += 3
	p.eat('\n') // a new line right after the opening quotes is not part of the string
	end := strings.Index(p.s[p.i:], delim)
	if end < 0 {
		return "", errTomlEOF
	}
	raw := p.s[p.i : p.i+end]
	p.i += end + 3
	for n := 0; n < 2 && p.peek() == delim[0]; n++ { // up to two quotes may end the content
		raw += string(delim[0])
		p.i++
	}
	if !escapes {
		return raw, nil
	}
	var b strings.Builder
	q := &tparser{s: raw}
	for !q.done() {
		c := q.s[q.i]
		q.i++
		if c != '\\' {
			b.WriteByte(c)
			continue
		}
		if !q.done() && (q.s[q.i] == '\n' || q.s[q.i] == ' ' || q.s[q.i] == '\t') {
			q.wsnl() // line-ending backslash
			continue
		}
		if err := q.escape(&b); err != nil {
			return "", err
		}
	}
	return b.String(), nil
}
