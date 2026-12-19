// Package screen keeps what a terminal shows, as a grid of characters, from
// the bytes a program writes to it, and finds on it the questions the program
// asks (menus, links, codes, fields to fill) so the chat can ask them instead.
package screen

import (
	"strconv"
	"strings"
	"unicode/utf8"
)

// Screen is a small terminal emulator: enough of VT100/xterm for full-screen
// CLIs (cursor moves, erasing, scrolling), without colours.
type Screen struct {
	Cols, Rows int
	grid       [][]rune
	// wrapped marks rows whose text went on to the next row by itself.
	wrapped  []bool
	row, col int
	// Links are the hyperlink targets seen (OSC 8), newest last.
	Links []string
	state int
	seq   []byte
	pend  []byte // an incomplete UTF-8 rune
}

const (
	stNormal = iota
	stEsc
	stCSI
	stOSC
	stOSCEsc
	stCharset
)

// New returns an empty screen.
func New(cols, rows int) *Screen {
	s := &Screen{Cols: cols, Rows: rows}
	s.clear()
	return s
}

func (s *Screen) clear() {
	s.grid = make([][]rune, s.Rows)
	s.wrapped = make([]bool, s.Rows)
	for i := range s.grid {
		s.grid[i] = blank(s.Cols)
	}
}

func blank(n int) []rune {
	r := make([]rune, n)
	for i := range r {
		r[i] = ' '
	}
	return r
}

// Write feeds program output to the screen.
func (s *Screen) Write(p []byte) (int, error) {
	for i := 0; i < len(p); i++ {
		b := p[i]
		switch s.state {
		case stNormal:
			switch {
			case b == 0x1b:
				s.state, s.seq = stEsc, s.seq[:0]
			case b == '\r':
				s.col = 0
			case b == '\n' || b == 0x0b || b == 0x0c:
				s.lineFeed()
			case b == '\b':
				if s.col > 0 {
					s.col--
				}
			case b == '\t':
				s.col = min((s.col/8+1)*8, s.Cols-1)
			case b < 0x20 || b == 0x7f:
			default:
				s.pend = append(s.pend, b)
				if utf8.FullRune(s.pend) {
					r, _ := utf8.DecodeRune(s.pend)
					s.pend = s.pend[:0]
					s.put(r)
				}
			}
		case stEsc:
			switch b {
			case '[':
				s.state = stCSI
			case ']':
				s.state = stOSC
			case '(', ')', '*', '+':
				s.state = stCharset
			case 'M': // reverse index
				if s.row == 0 {
					s.scrollDown()
				} else {
					s.row--
				}
				s.state = stNormal
			case 'c':
				s.clear()
				s.row, s.col = 0, 0
				s.state = stNormal
			default:
				s.state = stNormal
			}
		case stCharset:
			s.state = stNormal
		case stCSI:
			if b >= 0x40 && b <= 0x7e {
				s.csi(b, string(s.seq))
				s.state = stNormal
			} else {
				s.seq = append(s.seq, b)
			}
		case stOSC:
			switch b {
			case 0x07:
				s.osc(string(s.seq))
				s.state = stNormal
			case 0x1b:
				s.state = stOSCEsc
			default:
				if len(s.seq) < 8192 {
					s.seq = append(s.seq, b)
				}
			}
		case stOSCEsc:
			s.osc(string(s.seq))
			s.state = stNormal
		}
	}
	return len(p), nil
}

func (s *Screen) put(r rune) {
	if s.col >= s.Cols {
		s.wrapped[s.row] = true
		s.col = 0
		s.lineFeed()
		s.wrapped[s.row] = false
	}
	s.grid[s.row][s.col] = r
	s.col++
}

func (s *Screen) lineFeed() {
	if s.row == s.Rows-1 {
		copy(s.grid, s.grid[1:])
		copy(s.wrapped, s.wrapped[1:])
		s.grid[s.Rows-1] = blank(s.Cols)
		s.wrapped[s.Rows-1] = false
		return
	}
	s.row++
}

func (s *Screen) scrollDown() {
	copy(s.grid[1:], s.grid[:s.Rows-1])
	s.grid[0] = blank(s.Cols)
}

func params(seq string) []int {
	seq = strings.TrimLeft(seq, "?<>=")
	var out []int
	for _, p := range strings.Split(seq, ";") {
		n, _ := strconv.Atoi(p)
		out = append(out, n)
	}
	return out
}

func arg(p []int, i, def int) int {
	if i < len(p) && p[i] > 0 {
		return p[i]
	}
	return def
}

func clamp(v, lo, hi int) int { return max(lo, min(v, hi)) }

func (s *Screen) csi(final byte, seq string) {
	p := params(seq)
	switch final {
	case 'H', 'f':
		s.row, s.col = clamp(arg(p, 0, 1)-1, 0, s.Rows-1), clamp(arg(p, 1, 1)-1, 0, s.Cols-1)
	case 'A':
		s.row = clamp(s.row-arg(p, 0, 1), 0, s.Rows-1)
	case 'B', 'e':
		s.row = clamp(s.row+arg(p, 0, 1), 0, s.Rows-1)
	case 'C', 'a':
		s.col = clamp(s.col+arg(p, 0, 1), 0, s.Cols-1)
	case 'D':
		s.col = clamp(s.col-arg(p, 0, 1), 0, s.Cols-1)
	case 'E':
		s.row, s.col = clamp(s.row+arg(p, 0, 1), 0, s.Rows-1), 0
	case 'F':
		s.row, s.col = clamp(s.row-arg(p, 0, 1), 0, s.Rows-1), 0
	case 'G', '`':
		s.col = clamp(arg(p, 0, 1)-1, 0, s.Cols-1)
	case 'd':
		s.row = clamp(arg(p, 0, 1)-1, 0, s.Rows-1)
	case 'J':
		switch arg(p, 0, 0) {
		case 0:
			s.eraseLine(s.row, s.col, s.Cols)
			for r := s.row + 1; r < s.Rows; r++ {
				s.grid[r] = blank(s.Cols)
			}
		case 1:
			for r := 0; r < s.row; r++ {
				s.grid[r] = blank(s.Cols)
			}
			s.eraseLine(s.row, 0, s.col+1)
		default:
			s.clear()
		}
	case 'K':
		switch arg(p, 0, 0) {
		case 0:
			s.eraseLine(s.row, s.col, s.Cols)
		case 1:
			s.eraseLine(s.row, 0, s.col+1)
		default:
			s.eraseLine(s.row, 0, s.Cols)
		}
	case 'X':
		s.eraseLine(s.row, s.col, s.col+arg(p, 0, 1))
	case 'P':
		n := min(arg(p, 0, 1), s.Cols-s.col)
		line := s.grid[s.row]
		copy(line[s.col:], line[s.col+n:])
		s.eraseLine(s.row, s.Cols-n, s.Cols)
	case '@':
		n := min(arg(p, 0, 1), s.Cols-s.col)
		line := s.grid[s.row]
		copy(line[s.col+n:], line[s.col:s.Cols-n])
		s.eraseLine(s.row, s.col, s.col+n)
	case 'L':
		for range min(arg(p, 0, 1), s.Rows-s.row) {
			copy(s.grid[s.row+1:], s.grid[s.row:s.Rows-1])
			s.grid[s.row] = blank(s.Cols)
		}
	case 'M':
		for range min(arg(p, 0, 1), s.Rows-s.row) {
			copy(s.grid[s.row:], s.grid[s.row+1:])
			s.grid[s.Rows-1] = blank(s.Cols)
		}
	case 'S':
		for range arg(p, 0, 1) {
			copy(s.grid, s.grid[1:])
			s.grid[s.Rows-1] = blank(s.Cols)
		}
	case 'T':
		for range arg(p, 0, 1) {
			s.scrollDown()
		}
	case 'h', 'l':
		// The alternate screen starts empty.
		if strings.HasPrefix(seq, "?") && (strings.Contains(seq, "1049") || strings.Contains(seq, "47")) {
			s.clear()
			s.row, s.col = 0, 0
		}
	}
}

func (s *Screen) eraseLine(row, from, to int) {
	from, to = clamp(from, 0, s.Cols), clamp(to, 0, s.Cols)
	for c := from; c < to; c++ {
		s.grid[row][c] = ' '
	}
}

func (s *Screen) osc(seq string) {
	// 8;params;URI is a hyperlink; an empty URI ends it.
	if rest, ok := strings.CutPrefix(seq, "8;"); ok {
		if _, uri, ok := strings.Cut(rest, ";"); ok && uri != "" {
			if len(s.Links) == 0 || s.Links[len(s.Links)-1] != uri {
				s.Links = append(s.Links, uri)
				if len(s.Links) > 20 {
					s.Links = s.Links[1:]
				}
			}
		}
	}
}

// Lines returns the screen's rows, without trailing spaces.
func (s *Screen) Lines() []string {
	out := make([]string, s.Rows)
	for i, r := range s.grid {
		out[i] = strings.TrimRight(string(r), " ")
	}
	return out
}

// Wrapped reports whether a row's text goes on in the next row.
func (s *Screen) Wrapped(row int) bool { return row >= 0 && row < len(s.wrapped) && s.wrapped[row] }

// Text is the screen as text.
func (s *Screen) Text() string { return strings.Join(s.Lines(), "\n") }
